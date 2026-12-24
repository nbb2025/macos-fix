package audio

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type process struct {
	PID       int
	UID       int
	Path      string
	StartedAt time.Time
}

type appInfo struct {
	PID       int
	BundleID  string
	Path      string
	Coalition map[int]bool
}

type system struct {
	inspect func() (Output, bool, []Client, bool)
	apps    func(context.Context) ([]appInfo, error)
	process func(int) (process, bool)
	logs    func(context.Context, time.Time, time.Time) ([]byte, error)
	history func(context.Context, time.Time, time.Time, []string) ([]byte, error)
	apply   func(plan) error
}

func nativeSystem() system {
	return system{
		inspect: inspectNative, apps: listApps, process: inspectProcess,
		logs: readLogs, history: readHistory, apply: applyNative,
	}
}

func sameProcess(a, b process) bool {
	return a.PID > 1 && a.PID == b.PID && a.UID == b.UID && a.Path == b.Path &&
		!a.StartedAt.IsZero() && a.StartedAt.Equal(b.StartedAt)
}

func simulatorCallService(p process) bool {
	return filepath.IsAbs(p.Path) && filepath.Base(p.Path) == "callservicesd" &&
		strings.Contains(p.Path, "/CoreSimulator/") &&
		strings.Contains(p.Path, ".simruntime/Contents/Resources/RuntimeRoot/System/Library/")
}

func knownApp(app appInfo) string {
	if app.PID <= 1 || app.BundleID == "" || !filepath.IsAbs(app.Path) {
		return ""
	}
	switch {
	case app.BundleID == "com.google.antigravity":
		return "Antigravity"
	case strings.EqualFold(filepath.Base(app.Path), "Gemini.app"),
		strings.EqualFold(filepath.Base(app.Path), "Gemini Desktop.app"):
		return "Gemini"
	}
	return ""
}

var (
	appHeader = regexp.MustCompile(`^[0-9]+\) `)
	appPID    = regexp.MustCompile(`^pid = ([0-9]+)\b`)
	coalition = regexp.MustCompile(`^coalition:\s+\d+\s+\{([^}]*)\}`)
)

// Launch Services groups detached WebKit helpers with their owning app.
// Keep only recognized app records and their numeric member PIDs.
func parseApps(data []byte) []appInfo {
	var apps []appInfo
	var app appInfo
	flush := func() {
		if knownApp(app) != "" {
			apps = append(apps, app)
		}
		app = appInfo{}
	}
	s := bufio.NewScanner(bytes.NewReader(data))
	s.Buffer(make([]byte, 8192), 256*1024)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if appHeader.MatchString(line) {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, `bundleID="`):
			app.BundleID = strings.Trim(strings.TrimPrefix(line, "bundleID="), `"`)
		case strings.HasPrefix(line, `bundle path="`):
			app.Path = strings.Trim(strings.TrimPrefix(line, "bundle path="), `"`)
		case strings.HasPrefix(line, "pid = "):
			if m := appPID.FindStringSubmatch(line); m != nil {
				app.PID, _ = strconv.Atoi(m[1])
			}
		case strings.HasPrefix(line, "coalition:"):
			if m := coalition.FindStringSubmatch(line); m != nil {
				app.Coalition = make(map[int]bool)
				for _, field := range strings.Fields(m[1]) {
					if pid, err := strconv.Atoi(field); err == nil && pid > 1 {
						app.Coalition[pid] = true
					}
				}
			}
		}
	}
	flush()
	return apps
}

const lifecyclePredicate = `eventMessage CONTAINS "IOWorkLoopInit:" OR eventMessage CONTAINS "IOWorkLoopDeinit:"`
const logPredicate = `process == "coreaudiod" AND (eventMessage CONTAINS "Audio IO Overload thread:" OR ` + lifecyclePredicate + `)`

func readLogs(ctx context.Context, start, end time.Time) ([]byte, error) {
	return logWindow(ctx, start, end.Add(time.Second), logPredicate, 18*time.Second, 8*1024*1024)
}

// The overload's writer is not the affected thread. Fetch only lifecycle
// records for the daemon PID and affected TID pairs found in the short scan.
func readHistory(ctx context.Context, start, end time.Time, keys []string) ([]byte, error) {
	var filters []string
	for _, key := range keys {
		daemon, thread, _ := strings.Cut(key, "/")
		pid, errPID := strconv.ParseUint(daemon, 10, 32)
		tid, errTID := strconv.ParseUint(thread, 16, 64)
		if errPID != nil || errTID != nil || pid <= 1 || tid == 0 {
			return nil, errors.New("无效的音频线程标识")
		}
		filters = append(filters, fmt.Sprintf("(processIdentifier == %d AND threadIdentifier == 0x%x)", pid, tid))
	}
	if len(filters) == 0 {
		return nil, nil
	}
	predicate := "(" + strings.Join(filters, " OR ") + ") AND (" + lifecyclePredicate + ")"
	return logWindow(ctx, start, end, predicate, 35*time.Second, 512*1024)
}

func logWindow(ctx context.Context, start, end time.Time, predicate string, timeout time.Duration, maxBytes int) ([]byte, error) {
	args := []string{"show", "--style", "compact", "--timezone", "UTC", "--no-pager",
		"--start", fmt.Sprintf("@%d", start.Unix()),
		"--end", fmt.Sprintf("@%d", end.Unix()),
		"--predicate", predicate}
	return runBounded(ctx, timeout, maxBytes, "/usr/bin/log", args...)
}

func listApps(ctx context.Context) ([]appInfo, error) {
	data, err := runBounded(ctx, 4*time.Second, 2*1024*1024, "/usr/bin/lsappinfo", "list")
	if err != nil {
		return nil, err
	}
	return parseApps(data), nil
}

type boundedOutput struct {
	bytes.Buffer
	max      int
	overflow bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	size := len(p)
	left := b.max - b.Len()
	if len(p) > left {
		b.overflow = true
		p = p[:left]
	}
	_, _ = b.Buffer.Write(p)
	return size, nil
}

func runBounded(ctx context.Context, timeout time.Duration, max int, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	output := &boundedOutput{max: max}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if output.overflow {
		return nil, errors.New("系统输出超过诊断上限")
	}
	return output.Bytes(), nil
}

func PlayTest(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	const sound = "/System/Library/Sounds/Glass.aiff"
	if _, err := os.Stat(sound); err != nil {
		return errors.New("找不到系统测试音，请用本地音频复测")
	}
	if err := exec.CommandContext(ctx, "/usr/bin/afplay", "-v", "0.45", sound).Run(); err != nil {
		return errors.New("测试音播放失败，请检查当前输出设备")
	}
	return nil
}
