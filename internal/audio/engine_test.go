package audio

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const fixtureStart = `2026-10-15 06:09:30.001 Df coreaudiod[840:abc] (CoreAudio) HALS_IOContext_Legacy_Impl.cpp:1917 IOWorkLoopInit: 42 BuiltInSpeakerDevice (iOSSimulatorAudioDevice-3132-0): starting
`

const fixtureOverloads = `2026-10-15 06:09:45.100 Df coreaudiod[840:dec] (CoreAudio) Audio IO Overload thread: abc inputs: '<private>' outputs: '<private>'
2026-10-15 06:09:46.100 Df coreaudiod[840:def] (CoreAudio) Audio IO Overload thread: abc inputs: '<private>' outputs: '<private>'
2026-10-15 06:09:47.100 Df coreaudiod[840:dec] (CoreAudio) Audio IO Overload thread: abc inputs: '<private>' outputs: '<private>'
`

const fixtureStop = `2026-10-15 06:10:01.200 Df coreaudiod[840:abc] (CoreAudio) HALS_IOContext_Legacy_Impl.cpp:2300 IOWorkLoopDeinit: 42 BuiltInSpeakerDevice (iOSSimulatorAudioDevice-3132-0): stopping with error 0
`

func benchmarkMoment() time.Time {
	return time.Date(2026, 10, 15, 6, 10, 0, 0, time.UTC)
}

func fakeEngine() (*Engine, *time.Time, *process, *string) {
	at := benchmarkMoment()
	current := process{PID: 3132, UID: 501, StartedAt: at.Add(-2 * time.Minute),
		Path: "/Library/Developer/CoreSimulator/Profiles/Runtimes/iOS.simruntime/Contents/Resources/RuntimeRoot/System/Library/PrivateFrameworks/TelephonyUtilities.framework/callservicesd"}
	logs := fixtureStart + fixtureOverloads
	e := &Engine{
		uid: 501, allowRepair: true, now: func() time.Time { return at },
		system: system{
			logs: func(context.Context, time.Time, time.Time) ([]byte, error) { return []byte(logs), nil },
			inspect: func() (Output, bool, []Client, bool) {
				out := Output{Name: "MacBook Pro Speakers", UID: "BuiltInSpeakerDevice", Transport: "内置", SampleRate: 48000}
				clients := []Client{{PID: 891, Name: "corespeechd", Input: true}}
				if current.PID > 0 {
					clients = append(clients, Client{PID: current.PID, Name: "callservicesd", Output: true})
				}
				return out, true, clients, true
			},
			apps: func(context.Context) ([]appInfo, error) { return nil, nil },
			process: func(pid int) (process, bool) {
				return current, current.PID > 0 && current.PID == pid
			},
		},
	}
	return e, &at, &current, &logs
}

func TestRepairCorrelatesAudioThreadAndRechecksAfterReleasingIt(t *testing.T) {
	e, at, target, logs := fakeEngine()
	report, err := e.Diagnose(context.Background())
	if err != nil || report.Action == nil || report.Action.Kind != actionSimulator ||
		report.Overloads != 3 || report.Unattributed != 0 || len(report.Findings) != 1 ||
		report.Findings[0].Thread != "abc" || report.Findings[0].PID != target.PID {
		t.Fatalf("unexpected diagnosis: %+v, %v", report, err)
	}
	applies := 0
	e.system.apply = func(p plan) error {
		applies++
		if !sameProcess(p.Target, *target) || p.StreamKey != "840/abc" {
			t.Fatalf("repair targeted a different process: %+v", p)
		}
		target.PID = 0
		*logs += fixtureStop
		*at = at.Add(8 * time.Second)
		return nil
	}
	result, err := e.Repair(context.Background(), report.Action.ID)
	if err != nil || applies != 1 || !result.Verified || result.Overloads != 0 ||
		result.Report.Status != "ended" || result.Report.Action != nil {
		t.Fatalf("unexpected repair outcome: %+v, %v, applies=%d", result, err, applies)
	}
	if _, err = e.Repair(context.Background(), report.Action.ID); err == nil {
		t.Fatal("a previous diagnosis remained applicable after repair")
	}
}

func TestRepairRefusesToUseARecycledPID(t *testing.T) {
	e, _, target, _ := fakeEngine()
	report, err := e.Diagnose(context.Background())
	if err != nil || report.Action == nil {
		t.Fatalf("expected a pending action: %+v, %v", report, err)
	}
	target.StartedAt = target.StartedAt.Add(20 * time.Second)
	e.system.apply = func(plan) error {
		t.Fatal("sent a signal after target identity changed")
		return nil
	}
	result, err := e.Repair(context.Background(), report.Action.ID)
	if err != nil || result.Status != "changed" || result.Verified {
		t.Fatalf("unexpected stale action outcome: %+v, %v", result, err)
	}
	if result.Report.Action == nil || result.Report.Action.ID == report.Action.ID {
		t.Fatal("the refreshed report must have a different action token")
	}
}

func TestNoAutomaticActionForStoppedOrUnmatchedStreams(t *testing.T) {
	e, at, _, logs := fakeEngine()
	*at = at.Add(10 * time.Second)
	*logs += fixtureStop
	report, err := e.Diagnose(context.Background())
	if err != nil || report.Status != "ended" || report.Action != nil {
		t.Fatalf("already stopped thread offered a repair: %+v, %v", report, err)
	}
	*logs = fixtureStart + strings.ReplaceAll(fixtureOverloads, "coreaudiod[840:", "coreaudiod[841:")
	report, err = e.Diagnose(context.Background())
	if err != nil || report.Action != nil || report.Unattributed != 3 || len(report.Findings) != 0 {
		t.Fatalf("associated a thread across daemon PIDs: %+v, %v", report, err)
	}
}

func TestCompetingActiveAppIsReportedOnlyAsAComparison(t *testing.T) {
	e, _, target, logs := fakeEngine()
	target.Path = "/Applications/Gemini.app/Contents/MacOS/Gemini"
	*logs = fixtureOverloads
	e.system.apps = func(context.Context) ([]appInfo, error) {
		return parseApps([]byte(`3) "Gemini" ASN:0x0-0x123:
    bundleID="example.gemini"
    bundle path="/Applications/Gemini.app"
    pid = 3132 token=[pid=3132]
    coalition: 100 { 3132 3133 }
4) "Antigravity" ASN:0x0-0x124:
    bundleID="com.google.antigravity"
    bundle path="/Applications/Antigravity.app"
    pid = 3200 token=[pid=3200]
`)), nil
	}
	report, err := e.Diagnose(context.Background())
	if err != nil || report.Status != "suspected" || report.Action == nil ||
		report.Action.Kind != actionApp || report.Apps[0].State != "open" || report.Apps[1].State != "output" {
		t.Fatalf("app comparison classification is incorrect: %+v, %v", report, err)
	}
	e.system.logs = func(context.Context, time.Time, time.Time) ([]byte, error) {
		return nil, errors.New("log read denied")
	}
	report, err = e.Diagnose(context.Background())
	if err != nil || report.Status != "unavailable" || report.Action != nil {
		t.Fatalf("log errors must stop automatic actions: %+v, %v", report, err)
	}
}

// Only the overload messages are present in the 20-minute window. The
// simulator started 80 minutes ago and opened its output 38 seconds later.
const oldStart = "2026-10-15 04:50:38.552"

func longRunningEngine() (*Engine, *time.Time, *process, *string) {
	e, at, target, logs := fakeEngine()
	target.StartedAt = at.Add(-80 * time.Minute)
	*logs = fixtureOverloads
	e.system.history = func(context.Context, time.Time, time.Time, []string) ([]byte, error) {
		return []byte(oldStart + fixtureStart[23:]), nil
	}
	return e, at, target, logs
}

func TestRecoversLongRunningSimulatorAndChecksAgainBeforeActing(t *testing.T) {
	e, at, target, _ := longRunningEngine()
	reads := 0
	e.system.history = func(_ context.Context, start, end time.Time, keys []string) ([]byte, error) {
		reads++
		if !slices.Equal(keys, []string{"840/abc"}) || !start.Equal(target.StartedAt) || !end.Equal(at.Add(-20*time.Minute)) {
			t.Fatalf("unexpected history range or writer TID used: %v %v %v", keys, start, end)
		}
		// Older events cannot inflate the ten-minute count.
		data := oldStart + fixtureStart[23:] + "2026-10-15 04:51:00.000" + strings.SplitAfterN(fixtureOverloads, "\n", 2)[0][23:]
		if reads == 2 {
			data += "2026-10-15 05:48:00.000" + fixtureStop[23:]
		}
		return []byte(data), nil
	}
	e.system.apply = func(plan) error { t.Fatal("used a stale start after a stop"); return nil }
	report, err := e.Diagnose(context.Background())
	if err != nil || report.Action == nil || report.Action.Kind != actionSimulator || report.Unattributed != 0 ||
		report.Overloads != 3 || len(report.Findings) != 1 || report.Findings[0].StartedAt != "2026-10-15T04:50:38.552Z" {
		t.Fatalf("missing long-running match: %+v, %v", report, err)
	}
	result, err := e.Repair(context.Background(), report.Action.ID)
	if err != nil || reads != 2 || result.Status != "changed" || result.Report.Action != nil {
		t.Fatalf("history was not checked again: %+v, %v", result, err)
	}
}

func TestHistoryCannotAuthorizeAnUnconfirmedRepair(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		err  error
	}{
		{"unavailable", "", context.DeadlineExceeded},
		{"empty", "", nil},
		{"truncated", strings.Repeat("x", 300*1024), nil},
		{"different daemon", oldStart + strings.ReplaceAll(fixtureStart[23:], "[840:", "[841:"), nil},
		{"different thread", oldStart + strings.ReplaceAll(fixtureStart[23:], ":abc]", ":def]"), nil},
		{"different device", oldStart + strings.ReplaceAll(fixtureStart[23:], "BuiltInSpeakerDevice", "BluetoothDevice"), nil},
		{"older process", "2026-10-15 04:49:50.000" + fixtureStart[23:], nil},
		{"reused thread", oldStart + fixtureStart[23:] + "2026-10-15 05:01:00.000" +
			strings.ReplaceAll(fixtureStart[23:], "iOSSimulatorAudioDevice-3132-0", "BuiltInSpeakerDevice"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, _, _ := longRunningEngine()
			e.system.history = func(context.Context, time.Time, time.Time, []string) ([]byte, error) {
				return []byte(tc.data), tc.err
			}
			report, err := e.Diagnose(context.Background())
			if err != nil || report.Action != nil || !report.LogsAvailable || report.Overloads != 3 {
				t.Fatalf("unsafe match or lost recent sample: %+v, %v", report, err)
			}
		})
	}
}

func TestSkipsHistoryWithoutEligibleSimulatorOrUnresolvedOverloads(t *testing.T) {
	for _, change := range []string{"host", "other user", "short lived", "known route", "stopped", "few events", "idle"} {
		t.Run(change, func(t *testing.T) {
			e, at, p, logs := longRunningEngine()
			switch change {
			case "host":
				p.Path = "/System/Library/PrivateFrameworks/TelephonyUtilities.framework/callservicesd"
			case "other user":
				p.UID++
			case "short lived":
				p.StartedAt = at.Add(-time.Minute)
			case "known route":
				*logs = strings.ReplaceAll(fixtureStart, "iOSSimulatorAudioDevice-3132-0", "BuiltInSpeakerDevice") + *logs
			case "stopped":
				*at = at.Add(3 * time.Second)
				*logs += fixtureStop
			case "few events":
				*logs = strings.SplitAfterN(*logs, "\n", 2)[0]
			case "idle":
				p.PID = 0
			}
			e.system.history = func(context.Context, time.Time, time.Time, []string) ([]byte, error) {
				t.Fatal("unexpected history query")
				return nil, nil
			}
			report, err := e.Diagnose(context.Background())
			if err != nil || report.Action != nil {
				t.Fatalf("unexpected repair: %+v, %v", report, err)
			}
			if change == "stopped" && (report.Status != "ended" || report.Findings[0].StartedAt != "") {
				t.Fatalf("a stop alone is historical evidence: %+v", report)
			}
		})
	}
}

func TestHistoryRequiresCurrentOutputAndHonorsReadOnlyMode(t *testing.T) {
	e, _, target, _ := longRunningEngine()
	e.allowRepair = false
	report, err := e.Diagnose(context.Background())
	if err != nil || report.Status != "identified" || report.Action != nil || e.pending != nil {
		t.Fatalf("expected a read-only finding: %+v, %v", report, err)
	}
	e.allowRepair = true
	read := e.system.history
	e.system.history = func(ctx context.Context, start, end time.Time, keys []string) ([]byte, error) {
		target.PID = 0 // process exited while log show was running
		return read(ctx, start, end, keys)
	}
	report, err = e.Diagnose(context.Background())
	if err != nil || report.Action != nil || report.Status != "ended" {
		t.Fatalf("stale client used for an action: %+v, %v", report, err)
	}
}

func TestOlderOverloadsRemainVisibleWithoutAnActiveWarning(t *testing.T) {
	e, at, _, _ := longRunningEngine()
	*at = at.Add(2 * time.Minute)
	report, err := e.Diagnose(context.Background())
	if err != nil || report.Overloads != 3 || report.Status != "quiet" || report.Action != nil {
		t.Fatalf("stale warning or lost history: %+v, %v", report, err)
	}
}

func TestSimulatorRepairDrainsExitEventsButCountsNewOverloads(t *testing.T) {
	for _, tc := range []struct {
		name      string
		wantCount int
	}{
		{"exit only", 0},
		{"new overload", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, at, target, logs := longRunningEngine()
			e.drain = time.Second
			observing := false
			e.now = func() time.Time {
				if observing {
					observing = false
					start := *at
					*at = at.Add(7 * time.Second)
					return start
				}
				return *at
			}
			report, err := e.Diagnose(context.Background())
			if err != nil || report.Action == nil {
				t.Fatalf("missing action: %+v, %v", report, err)
			}
			e.system.apply = func(p plan) error {
				if !sameProcess(p.Target, *target) {
					t.Fatalf("wrong target: %+v", p)
				}
				target.PID = 0
				*logs += "2026-10-15 06:10:00.100" + fixtureStop[23:] +
					"2026-10-15 06:10:00.103 Df coreaudiod[840:dec] Audio IO Overload thread: abc\n"
				if tc.wantCount > 0 {
					*logs += "2026-10-15 06:10:03.000 Df coreaudiod[840:dec] Audio IO Overload thread: 456\n"
				}
				observing = true
				return nil
			}
			res, err := e.Repair(context.Background(), report.Action.ID)
			if err != nil || res.Verified != (tc.wantCount == 0) || res.WindowSeconds != 6 ||
				res.Overloads != tc.wantCount || res.Report.Overloads != 4+tc.wantCount || res.Report.Action != nil {
				t.Fatalf("incorrect observation: %+v, %v", res, err)
			}
		})
	}
}
