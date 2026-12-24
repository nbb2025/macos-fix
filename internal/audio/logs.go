package audio

import (
	"bufio"
	"bytes"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	logContext = regexp.MustCompile(`coreaudiod\[([0-9]+):([0-9a-fA-F]+)\]`)
	lifecycle  = regexp.MustCompile(`IOWorkLoop(Init|Deinit):\s+\d+\s+([^\s]+)\s+\(([^)]+)\):`)
	overload   = regexp.MustCompile(`Audio IO Overload thread:\s+(?:0x)?([0-9a-fA-F]+)\b`)
	simRoute   = regexp.MustCompile(`^iOSSimulatorAudioDevice-([0-9]+)-[0-9]+$`)
)

type stream struct {
	Key       string
	Thread    string
	OutputUID string
	Route     string
	Started   time.Time
	Ended     time.Time
	First     time.Time
	Last      time.Time
	Count     int
	Recent    int
}

type logSample struct {
	Streams []*stream
	Events  []time.Time
	Partial bool
}

// log show supplies the writer TID in the prefix. For overloads use the
// affected TID in the message instead. Include the daemon PID to separate
// Core Audio restarts and split reused TIDs at each start/stop boundary.
func parseLogs(data []byte, since, until time.Time) logSample {
	var sample logSample
	current := make(map[string]*stream)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 8192), 256*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 23 {
			continue
		}
		at, err := time.Parse("2006-01-02 15:04:05.000", line[:23])
		if err != nil || at.After(until) {
			continue
		}
		context := logContext.FindStringSubmatch(line)
		if context == nil {
			continue
		}
		writer := strings.ToLower(context[2])
		if m := lifecycle.FindStringSubmatch(line); m != nil {
			key := context[1] + "/" + writer
			if m[1] == "Init" {
				if old := current[key]; old != nil && old.Ended.IsZero() {
					old.Ended = at
				}
				current[key] = &stream{Key: key, Thread: writer, OutputUID: m[2], Route: m[3], Started: at}
			} else if old := current[key]; old != nil {
				// The start can predate the log window. A stop identifies
				// historical events but must never produce a live target.
				if old.Started.IsZero() {
					old.OutputUID, old.Route = m[2], m[3]
				}
				old.Ended = at
				delete(current, key)
			}
			continue
		}
		m := overload.FindStringSubmatch(line)
		if m == nil || at.Before(since) {
			continue
		}
		thread := strings.ToLower(m[1])
		key := context[1] + "/" + thread
		source := current[key]
		if source == nil {
			source = &stream{Key: key, Thread: thread}
			current[key] = source
		}
		if source.Count == 0 {
			source.First = at
			sample.Streams = append(sample.Streams, source)
		}
		source.Count++
		if until.Sub(at) <= activeWindow {
			source.Recent++
		}
		source.Last = at
		sample.Events = append(sample.Events, at)
	}
	sample.Partial = scanner.Err() != nil
	sort.SliceStable(sample.Streams, func(i, j int) bool {
		return sample.Streams[i].Last.After(sample.Streams[j].Last)
	})
	return sample
}

func (s *stream) simulatorPID() int {
	match := simRoute.FindStringSubmatch(s.Route)
	if match == nil {
		return 0
	}
	pid, _ := strconv.Atoi(match[1])
	return pid
}

func (s logSample) countFrom(start time.Time) int {
	count := 0
	for _, event := range s.Events {
		if !event.Before(start) {
			count++
		}
	}
	return count
}

func timeline(events []time.Time, since, until time.Time) []Bucket {
	buckets := make(map[int64]int)
	for _, event := range events {
		buckets[event.Truncate(time.Minute).Unix()]++
	}
	var result []Bucket
	for at := since.Truncate(time.Minute); !at.After(until); at = at.Add(time.Minute) {
		result = append(result, Bucket{At: stamp(at), Count: buckets[at.Unix()]})
	}
	return result
}
