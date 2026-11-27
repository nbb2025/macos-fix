//go:build darwin && cgo

package audio

/*
#cgo LDFLAGS: -framework CoreAudio -framework CoreFoundation -framework AppKit
#include <stdlib.h>
#include "native.h"
*/
import "C"

import (
	"errors"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func inspectNative() (Output, bool, []Client, bool) {
	var raw C.MFOutput
	outOK := C.mf_default_output(&raw) != 0
	out := Output{
		Name: C.GoString(&raw.name[0]), UID: C.GoString(&raw.uid[0]),
		SampleRate: float64(raw.rate), Running: raw.running != 0,
		Transport: "其他", Mute: "unknown",
	}
	switch uint32(raw.transport) {
	case 0x626c746e: // 'bltn'
		out.Transport = "内置"
	case 0x76697274: // 'virt'
		out.Transport = "虚拟"
	case 0x626c7565, 0x626c6561: // 'blue', 'blea'
		out.Transport = "蓝牙"
	case 0x75736220: // 'usb '
		out.Transport = "USB"
	case 0x61697270: // 'airp'
		out.Transport = "隔空播放"
	}
	if outOK && raw.mute >= 0 {
		out.Mute = "off"
		if raw.mute != 0 {
			out.Mute = "on"
		}
	}

	var list *C.uint32_t
	var count C.uint32_t
	clientsOK := C.mf_audio_client_ids(&list, &count) != 0
	defer C.free(unsafe.Pointer(list))
	clients := make([]Client, 0, int(count))
	byPID := make(map[int]int)
	for _, id := range unsafe.Slice(list, int(count)) {
		var rawClient C.MFClient
		if C.mf_audio_client(id, &rawClient) == 0 || (rawClient.input == 0 && rawClient.output == 0) {
			continue
		}
		pid := int(rawClient.pid)
		if index, exists := byPID[pid]; exists {
			clients[index].Input = clients[index].Input || rawClient.input != 0
			clients[index].Output = clients[index].Output || rawClient.output != 0
			continue
		}
		bundleID := C.GoString(&rawClient.bundle[0])
		name := bundleID
		if p, ok := inspectProcess(pid); ok {
			name = filepath.Base(p.Path)
		}
		byPID[pid] = len(clients)
		clients = append(clients, Client{
			PID: pid, BundleID: bundleID, Name: name, Input: rawClient.input != 0, Output: rawClient.output != 0,
		})
	}
	return out, outOK, clients, clientsOK
}

func inspectProcess(pid int) (process, bool) {
	var raw C.MFProcess
	if C.mf_process(C.int(pid), &raw) == 0 {
		return process{}, false
	}
	return process{
		PID: pid, UID: int(raw.uid), Path: C.GoString(&raw.path[0]),
		StartedAt: time.Unix(int64(raw.startSeconds), int64(raw.startMicroseconds)*1000),
	}, true
}

func applyNative(p plan) error {
	current, exists := inspectProcess(p.Target.PID)
	if !exists || !sameProcess(p.Target, current) || current.UID != os.Getuid() {
		return errors.New("目标进程已变化，请重新诊断")
	}
	if p.Kind == actionSimulator && simulatorCallService(current) {
		if err := unix.Kill(current.PID, unix.SIGTERM); err != nil {
			return errors.New("无法停止这条模拟器音频进程")
		}
		return nil
	}
	if p.Kind == actionApp && knownApp(p.App) != "" && p.App.PID == current.PID {
		bundle, path := C.CString(p.App.BundleID), C.CString(p.App.Path)
		defer C.free(unsafe.Pointer(bundle))
		defer C.free(unsafe.Pointer(path))
		if C.mf_quit_application(C.int(current.PID), bundle, path) == 0 {
			return errors.New("App 没有接受退出请求，请检查是否有保存提示")
		}
		return nil
	}
	return errors.New("当前诊断没有可执行的修复")
}
