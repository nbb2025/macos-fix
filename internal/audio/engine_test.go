package audio

import (
	"context"
	"errors"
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
