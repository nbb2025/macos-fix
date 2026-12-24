package audio

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"
)

const (
	lookback          = 10 * time.Minute
	lifecycleLookback = 20 * time.Minute
	maxHistory        = 6 * time.Hour
	maxHistoryThreads = 8
	activeWindow      = 90 * time.Second
	minimumOverloads  = 3
	actionSimulator   = "simulator"
	actionApp         = "app-comparison"

	// Allow a bounded lifecycle lookup in addition to the normal sample.
	DiagnoseTimeout = time.Minute
	RepairTimeout   = 2*DiagnoseTimeout + 10*time.Second
)

type plan struct {
	Kind      string
	Target    process
	StreamKey string
	Started   time.Time
	App       appInfo
	Action    Action
}

type Engine struct {
	mu          sync.Mutex
	system      system
	now         func() time.Time
	settle      time.Duration
	drain       time.Duration
	uid         int
	allowRepair bool
	pending     *plan
}

func New(allowRepair bool) *Engine {
	return &Engine{system: nativeSystem(), now: time.Now, settle: 6 * time.Second, drain: time.Second,
		uid: os.Getuid(), allowRepair: allowRepair}
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func (e *Engine) Diagnose(ctx context.Context) (Report, error) {
	if !e.mu.TryLock() {
		return Report{}, errors.New("扬声器检查正在进行")
	}
	defer e.mu.Unlock()
	report, next, _ := e.scan(ctx)
	e.pending = next
	return report, ctx.Err()
}

func (e *Engine) scan(ctx context.Context) (Report, *plan, logSample) {
	at := e.now()
	since := at.Add(-lookback)
	cutoff := at.Add(-lifecycleLookback).Truncate(time.Second)
	raw, logErr := e.system.logs(ctx, cutoff, at)
	output, outputOK, clients, clientsOK := e.system.inspect()
	sample := parseLogs(raw, since, at)
	var historyRead, historyFailed bool
	if logErr == nil && !sample.Partial && outputOK && clientsOK {
		if start, keys := e.historyQuery(sample, clients, cutoff, at); len(keys) > 0 {
			historyRead = true
			history, err := e.system.history(ctx, start, cutoff, keys)
			historyFailed = err != nil
			if err == nil {
				// Replay in order, including intervening stops and reused IDs.
				// Only the same ten minutes of overloads count toward a repair.
				expanded := parseLogs(slices.Concat(history, []byte{'\n'}, raw), since, at)
				historyFailed = expanded.Partial
				if !historyFailed {
					sample = expanded
				}
			}
			// The lookup can take seconds. Never act on the old client list.
			output, outputOK, clients, clientsOK = e.system.inspect()
		}
	}
	apps, appErr := e.system.apps(ctx)
	report := Report{
		At: stamp(at), Since: stamp(since), Output: output, OutputAvailable: outputOK,
		ClientsAvailable: clientsOK, LogsAvailable: logErr == nil && !sample.Partial, Clients: clients,
		Overloads: len(sample.Events),
	}
	if report.LogsAvailable {
		report.Timeline = timeline(sample.Events, since, at)
	}
	for _, event := range sample.Events {
		report.LastOverload = stamp(event)
	}

	var exactPlans []plan
	var recentUnknown int
	for _, stream := range sample.Streams {
		if stream.simulatorPID() <= 1 {
			report.Unattributed += stream.Count
			recentUnknown += stream.Recent
			continue
		}
		finding, target := e.simulatorFinding(stream, report)
		report.Findings = append(report.Findings, finding)
		if target != nil {
			exactPlans = append(exactPlans, *target)
		}
	}
	checks, appsWithOutput := appChecks(apps, clients, appErr == nil, clientsOK)
	report.Apps = checks
	if historyFailed || (historyRead && len(exactPlans) == 0 && recentUnknown >= minimumOverloads) {
		report.Status, report.Title = "suspected", "未能确认超时来源"
		report.Detail = "查过较早的音频线程记录，仍无法确认是哪个进程触发了超时。可暂停模拟器音频后复测。"
		if historyFailed {
			report.Detail = "未能完整读取较早的音频线程记录。已保留近期超时，请稍后重新诊断。"
		}
		return report, nil, sample
	}
	selected := e.choose(&report, exactPlans, appsWithOutput, recentUnknown)
	if !e.allowRepair || ctx.Err() != nil {
		selected = nil
	}
	if selected != nil {
		var id [16]byte
		rand.Read(id[:])
		selected.Action.ID = hex.EncodeToString(id[:])
		report.Action = &selected.Action
	}
	return report, selected, sample
}

// A long-running simulator can keep the same audio thread for hours. Its
// process start bounds the search, but is never proof of thread ownership.
func (e *Engine) historyQuery(sample logSample, clients []Client, cutoff, at time.Time) (time.Time, []string) {
	var keys []string
	for _, s := range sample.Streams {
		if s.Started.IsZero() && s.Ended.IsZero() && s.Recent >= minimumOverloads {
			keys = append(keys, s.Key)
			if len(keys) == maxHistoryThreads {
				break
			}
		}
	}
	if len(keys) == 0 {
		return time.Time{}, nil
	}
	start := cutoff
	for _, client := range clients {
		if !client.Output {
			continue
		}
		p, ok := e.system.process(client.PID)
		if ok && p.UID == e.uid && simulatorCallService(p) && !p.StartedAt.IsZero() && p.StartedAt.Before(start) {
			start = p.StartedAt
		}
	}
	if !start.Before(cutoff) {
		return time.Time{}, nil
	}
	if limit := at.Add(-maxHistory); start.Before(limit) {
		start = limit
	}
	return start, keys
}

func (e *Engine) simulatorFinding(s *stream, report Report) (Finding, *plan) {
	pid := s.simulatorPID()
	f := Finding{
		Title: "iOS 模拟器音频", PID: pid, Thread: s.Thread, Route: s.OutputUID,
		Overloads: s.Count, FirstAt: stamp(s.First), LastAt: stamp(s.Last),
		StartedAt: stamp(s.Started), EndedAt: stamp(s.Ended),
		State: "observed", Reason: "Core Audio 将这个超时线程关联到了模拟器音频设备和进程号。",
	}
	if !s.Ended.IsZero() {
		f.State = "ended"
		f.Reason = "同一线程已有结束记录，保留这段证据供核对。"
		return f, nil
	}
	p, exists := e.system.process(pid)
	if !exists {
		f.Reason = "这个音频设备对应的进程目前不可查询。"
		if report.ClientsAvailable && !isOutputClient(report.Clients, pid) {
			f.State = "ended"
			f.Reason = "活动音频客户端已没有这个进程。"
		}
		return f, nil
	}
	if !simulatorCallService(p) || p.StartedAt.IsZero() || p.StartedAt.After(s.Started) {
		f.Reason = "当前进程无法与当时的模拟器通话服务对应。"
		return f, nil
	}
	f.Title = "iOS 模拟器通话服务"
	canAct := p.UID == e.uid && report.OutputAvailable && report.Output.UID == s.OutputUID &&
		report.ClientsAvailable && report.LogsAvailable && isOutputClient(report.Clients, pid) &&
		s.Recent >= minimumOverloads
	if !canAct {
		f.Reason = "已核对到模拟器通话服务。当前输出状态或近期超时不足以触发自动修复。"
		return f, nil
	}
	f.State = "active"
	f.Reason = "线程、扬声器路由、进程身份和活动音频输出均已对应。"
	return f, &plan{
		Kind: actionSimulator, Target: p, StreamKey: s.Key, Started: s.Started,
		Action: Action{
			Kind: actionSimulator, Label: "一键修复",
			Detail: "释放这条模拟器音频进程并复查。该进程正在处理的模拟通话或音频会中断。",
		},
	}
}

func isOutputClient(clients []Client, pid int) bool {
	for _, client := range clients {
		if client.PID == pid && client.Output {
			return true
		}
	}
	return false
}

func appChecks(apps []appInfo, clients []Client, appsOK, clientsOK bool) ([]AppCheck, []appInfo) {
	var checks []AppCheck
	var withOutput []appInfo
	for _, name := range []string{"Antigravity", "Gemini"} {
		check := AppCheck{Name: name, State: "closed", Detail: "应用未运行"}
		if !appsOK {
			check.State, check.Detail = "unknown", "无法读取应用状态"
		}
		for _, app := range apps {
			if knownApp(app) != name {
				continue
			}
			if check.State != "output" {
				check.State, check.Detail = "open", "正在运行，未发现它有活动音频输出"
				if !clientsOK {
					check.Detail = "正在运行，音频客户端列表不可用"
				}
			}
			for _, client := range clients {
				if client.Output && (client.PID == app.PID || app.Coalition[client.PID]) {
					check.State, check.Detail = "output", fmt.Sprintf("正在输出音频 · PID %d", client.PID)
					withOutput = append(withOutput, app)
					break
				}
			}
		}
		checks = append(checks, check)
	}
	return checks, withOutput
}

func (e *Engine) choose(r *Report, exact []plan, appOutput []appInfo, recentUnknown int) *plan {
	if !r.OutputAvailable || !r.LogsAvailable {
		r.Status, r.Title, r.Detail = "unavailable", "音频诊断未完成", "无法取得当前输出或系统音频日志，请重新诊断。"
		return nil
	}
	if len(exact) == 1 {
		r.Status, r.Title = "identified", "iOS 模拟器通话服务触发了超时"
		r.Detail = "已对上出错线程和当前活动的音频进程。"
		return &exact[0]
	}
	if len(exact) > 1 {
		r.Status, r.Title = "suspected", "多个模拟器进程出现超时"
		r.Detail = "下方列有各自的线程与进程。暂停当前模拟任务后重新诊断。"
		return nil
	}
	if r.Overloads == 0 {
		r.Status, r.Title, r.Detail = "quiet", "最近未见音频超时", "如果正听到杂音或断续，保持播放并重新诊断。"
		if r.Output.Mute == "on" {
			r.Title, r.Detail = "当前输出已静音", "可在 macOS 声音设置中检查音量。"
		}
		return nil
	}
	hasUnfinished := slices.ContainsFunc(r.Findings, func(f Finding) bool { return f.State != "ended" })
	if len(r.Findings) > 0 && !hasUnfinished && recentUnknown < minimumOverloads {
		r.Status, r.Title, r.Detail = "ended", "模拟器的异常音频已结束", "日志保留了此前的超时记录。可播放测试音确认现在的听感。"
		return nil
	}
	if len(r.Findings) == 0 && recentUnknown == 0 {
		r.Status, r.Title = "quiet", "近 90 秒未见新超时"
		r.Detail = "下方统计包含较早的记录。如果仍有破音，请在播放时重新诊断。"
		return nil
	}
	if r.ClientsAvailable && len(appOutput) == 1 && recentUnknown >= minimumOverloads {
		app := appOutput[0]
		p, exists := e.system.process(app.PID)
		if exists && p.UID == e.uid && !p.StartedAt.IsZero() {
			name := knownApp(app)
			r.Status, r.Title = "suspected", name+" 正在输出音频"
			r.Detail = "同期有超时记录，尚未定位到同一线程。可以退出这个 App 做对照。"
			return &plan{
				Kind: actionApp, Target: p, App: app,
				Action: Action{Kind: actionApp, Label: "退出 " + name + " 并复查",
					Detail: "请先保存工作。macOS 会向此 App 发送正常退出请求，然后复查音频日志。"},
			}
		}
	}
	r.Status, r.Title, r.Detail = "suspected", "已记录音频超时", "还缺少可对应的活动进程。保持出现问题的声音在播放，再诊断一次。"
	return nil
}

func equalPlan(a, b *plan) bool {
	return a != nil && b != nil && a.Kind == b.Kind && sameProcess(a.Target, b.Target) &&
		a.StreamKey == b.StreamKey && a.Started.Equal(b.Started) &&
		a.App.BundleID == b.App.BundleID && a.App.Path == b.App.Path
}

func (e *Engine) Repair(ctx context.Context, id string) (Result, error) {
	if !e.allowRepair {
		return Result{}, errors.New("当前模式仅支持只读诊断")
	}
	if !e.mu.TryLock() {
		return Result{}, errors.New("扬声器检查正在进行")
	}
	defer e.mu.Unlock()
	old := e.pending
	if old == nil || id == "" || id != old.Action.ID {
		return Result{}, errors.New("请重新诊断后选择显示的修复操作")
	}
	before, current, _ := e.scan(ctx)
	e.pending = current
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if !equalPlan(old, current) {
		return Result{Report: before, Status: "changed", Message: "诊断时的音频状态已变化，请查看新的结果。", Overloads: -1}, nil
	}
	if err := e.system.apply(*current); err != nil {
		return Result{Report: before, Status: "failed", Message: err.Error(), Overloads: -1}, nil
	}
	// A final overload may be logged just after IOWorkLoopDeinit. Let
	// the simulator drain before starting the full observation window.
	var drain time.Duration
	if current.Kind == actionSimulator {
		drain = e.drain
	}
	started := e.now().Add(drain)
	timer := time.NewTimer(drain + e.settle)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	observed := e.now().Sub(started)
	after, next, sample := e.scan(ctx)
	e.pending = next
	result := Result{
		Report: after, Status: "retest", Overloads: -1,
		WindowSeconds: int(observed.Seconds()),
		Message:       "已发出退出请求，等待进程退出或请核对 App 的保存提示。",
	}
	if after.LogsAvailable {
		result.Overloads = sample.countFrom(started)
	}
	target, exists := e.system.process(current.Target.PID)
	if (exists && sameProcess(current.Target, target)) || isOutputClient(after.Clients, current.Target.PID) {
		return result, ctx.Err()
	}
	result.Message = "目标进程已退出。请播放测试音确认听感。"
	if !after.ClientsAvailable || !after.OutputAvailable || before.Output.UID != after.Output.UID {
		result.Message = "无法确认原输出设备和音频进程状态，请重新诊断。"
		return result, ctx.Err()
	}
	if result.Overloads == 0 {
		result.Status = "verified"
		result.Verified = true
		result.Message = "目标进程已退出，复查期间未出现新的音频超时。请试听确认。"
	} else if result.Overloads > 0 {
		result.Message = "目标进程已退出，但复查期间仍有新的音频超时。请查看下方诊断结果。"
	}
	return result, ctx.Err()
}
