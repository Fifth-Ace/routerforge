//go:build linux

package main

import (
	"context"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

// Fixed-size buffer, with an explicit overflow failure instead of silent
// truncation. Never include captured CLI output in errors, logs or API JSON.
type nativeConfigBuffer struct {
	data     []byte
	overflow bool
}

func (b *nativeConfigBuffer) Write(p []byte) (int, error) {
	if len(p) > cap(b.data)-len(b.data) {
		b.overflow = true
		return 0, ub.ErrNativeConfig
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

type nativeStderr struct{ seen bool }

func (s *nativeStderr) Write(p []byte) (int, error) {
	if len(p) > 0 {
		s.seen = true
	}
	return len(p), nil
}

func readKeeneticRunningConfig(parent context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	cmd, err := safety.CommandContext(ctx, "/bin/ndmc", "-c", "show running-config")
	if err != nil {
		return nil, ub.ErrNativeConfig
	}
	cmd.WaitDelay = 2 * time.Second
	out := nativeConfigBuffer{data: make([]byte, 0, ub.MaxNativeConfigBytes)}
	stderr := nativeStderr{}
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	e := cmd.Run()
	if ctx.Err() != nil {
		clear(out.data)
		return nil, ctx.Err()
	}
	if e != nil || out.overflow || stderr.seen {
		clear(out.data)
		return nil, ub.ErrNativeConfig
	}
	return out.data, nil
}
