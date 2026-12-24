package main

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// App is bound to the frontend. All Kubernetes access is read-only.
type App struct {
	ctx      context.Context
	mu       sync.Mutex
	clusters map[string]*Cluster
	subs     map[string]*subscription
	settings *settingsStore
	envReady chan struct{}
	seq      atomic.Uint64
	insights *insightsEngine
	aiOnce   sync.Once
	aiState  *aiState // use ai()
	notifier notifier
	// onEmit replaces the Wails event bus in tests.
	onEmit func(name string, data any)
}

func NewApp() *App {
	a := &App{
		clusters: map[string]*Cluster{},
		subs:     map[string]*subscription{},
		settings: newSettingsStore(),
		envReady: make(chan struct{}),
	}
	a.insights = newInsightsEngine(a, a.settings.insightsDir())
	return a
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	go func() {
		importLoginShellEnv()
		close(a.envReady)
	}()
	a.insights.start()
}

func (a *App) shutdown(ctx context.Context) {
	a.insights.stop()
	a.closeAI()
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, s := range a.subs {
		s.cancel()
		delete(a.subs, id)
	}
}

func (a *App) emit(name string, data any) {
	if a.onEmit != nil {
		a.onEmit(name, data)
		return
	}
	if a.ctx == nil {
		return
	}
	wruntime.EventsEmit(a.ctx, name, data)
}

func (a *App) newID(prefix string) string {
	return fmt.Sprintf("%s%d", prefix, a.seq.Add(1))
}

// StopAll stops every subscription and log stream of one context. The
// frontend calls it when it leaves a cluster view.
func (a *App) StopAll(ctxName string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, s := range a.subs {
		if ctxName == "" || s.context == ctxName {
			s.cancel()
			delete(a.subs, id)
		}
	}
}

// ActiveStreams returns the number of open watches and log streams. It
// helps to find leaks during development.
func (a *App) ActiveStreams() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.subs)
}
