//go:build !darwin || !cgo

package audio

import "errors"

func inspectNative() (Output, bool, []Client, bool) {
	return Output{}, false, nil, false
}

func inspectProcess(int) (process, bool) { return process{}, false }

func applyNative(plan) error { return errors.New("扬声器修复需要 macOS 原生版本") }
