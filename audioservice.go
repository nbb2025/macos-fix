package main

import (
	"context"
	"errors"

	"github.com/nbb2025/macos-fix/internal/audio"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type AudioService struct {
	engine *audio.Engine
	ctx    context.Context
}

func (s *AudioService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	return nil
}

func (s *AudioService) Inspect() (audio.Report, error) {
	ctx, cancel := context.WithTimeout(s.ctx, audio.DiagnoseTimeout)
	defer cancel()
	return s.engine.Diagnose(ctx)
}

func (s *AudioService) Fix(id string) (audio.Result, error) {
	ctx, cancel := context.WithTimeout(s.ctx, audio.RepairTimeout)
	defer cancel()
	return s.engine.Repair(ctx, id)
}

func (s *AudioService) PlayTestSound() error {
	if !nativeAudioActions() {
		return errors.New("测试音需要 macOS 原生版本")
	}
	return audio.PlayTest(s.ctx)
}
