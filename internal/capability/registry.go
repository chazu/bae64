// Package capability is the daemon-side registry that aggregates built-in
// and app-registered capabilities. The /cmd handler dispatches against it.
//
// Built-ins run in-process via call/download functions. App capabilities
// reach their owning process via the local IPC layer (loopback HTTP).
package capability

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/chazu/bae64/proto"
)

type Source struct {
	Kind  string // "builtin" | "app"
	AppID string // empty for builtins
}

type CallFunc func(ctx context.Context, args json.RawMessage) (json.RawMessage, error)

type DownloadFunc func(ctx context.Context, args json.RawMessage, w io.Writer) (contentType string, err error)

// Entry is one row in the registry. Exactly one of Call/Download is set
// based on the manifest's Kind.
type Entry struct {
	Manifest proto.CapabilityManifest
	Source   Source
	Call     CallFunc
	Download DownloadFunc
	validate *jsonschema.Schema // compiled args_schema
}

type Registry struct {
	mu      sync.RWMutex
	entries map[string]*Entry
}

func NewRegistry() *Registry {
	return &Registry{entries: make(map[string]*Entry)}
}

// AddBuiltinCall registers a call-kind built-in. argsSchema may be nil to
// skip validation (used by trivial built-ins until manifests catch up).
func (r *Registry) AddBuiltinCall(m proto.CapabilityManifest, fn CallFunc) error {
	if m.Kind == "" {
		m.Kind = proto.KindCall
	}
	if m.Kind != proto.KindCall {
		return fmt.Errorf("AddBuiltinCall: expected kind=call, got %s", m.Kind)
	}
	return r.add(&Entry{
		Manifest: m,
		Source:   Source{Kind: "builtin"},
		Call:     fn,
	})
}

func (r *Registry) AddBuiltinDownload(m proto.CapabilityManifest, fn DownloadFunc) error {
	if m.Kind == "" {
		m.Kind = proto.KindDownload
	}
	if m.Kind != proto.KindDownload {
		return fmt.Errorf("AddBuiltinDownload: expected kind=download, got %s", m.Kind)
	}
	return r.add(&Entry{
		Manifest: m,
		Source:   Source{Kind: "builtin"},
		Download: fn,
	})
}

// AddApp registers a capability proxied to an app over local IPC. The
// caller wires Call (or Download) to a closure that forwards to the app.
func (r *Registry) AddApp(appID string, m proto.CapabilityManifest, call CallFunc, dl DownloadFunc) error {
	switch m.Kind {
	case proto.KindCall:
		if call == nil {
			return fmt.Errorf("call kind requires Call func")
		}
	case proto.KindDownload:
		if dl == nil {
			return fmt.Errorf("download kind requires Download func")
		}
	default:
		return fmt.Errorf("kind %s not supported in M3", m.Kind)
	}
	return r.add(&Entry{
		Manifest: m,
		Source:   Source{Kind: "app", AppID: appID},
		Call:     call,
		Download: dl,
	})
}

func (r *Registry) add(e *Entry) error {
	if e.Manifest.Name == "" {
		return fmt.Errorf("capability name required")
	}
	if len(e.Manifest.ArgsSchema) > 0 {
		s, err := compileSchema(e.Manifest.ArgsSchema)
		if err != nil {
			return fmt.Errorf("compile args_schema for %s: %w", e.Manifest.Name, err)
		}
		e.validate = s
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries[e.Manifest.Name] = e
	return nil
}

// RemoveApp drops every capability sourced from the given app id. Called
// when an app exits (M3 has no liveness probe yet; manifests are
// re-published on each app start, so stale entries get replaced cleanly).
func (r *Registry) RemoveApp(appID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for name, e := range r.entries {
		if e.Source.Kind == "app" && e.Source.AppID == appID {
			delete(r.entries, name)
			n++
		}
	}
	return n
}

func (r *Registry) Get(name string) (*Entry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[name]
	return e, ok
}

func (r *Registry) Manifests() []proto.CapabilityManifest {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]proto.CapabilityManifest, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, e.Manifest)
	}
	return out
}

// Validate runs JSON Schema validation on args. Returns nil if no schema
// is registered (back-compat for built-ins without explicit schemas).
func (e *Entry) Validate(args json.RawMessage) error {
	if e.validate == nil {
		return nil
	}
	var v any
	if err := json.Unmarshal(args, &v); err != nil {
		return fmt.Errorf("decode args for validation: %w", err)
	}
	if err := e.validate.Validate(v); err != nil {
		return fmt.Errorf("args schema: %w", err)
	}
	return nil
}

func compileSchema(raw json.RawMessage) (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	if err := c.AddResource("inline.json", v); err != nil {
		return nil, err
	}
	return c.Compile("inline.json")
}
