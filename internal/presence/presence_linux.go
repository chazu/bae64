package presence

import (
	"fmt"
	"os"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/screensaver"
	"github.com/jezek/xgb/xproto"
)

type linuxSource struct {
	fallback bool
}

// New returns an X11 idle-time source. On Wayland-only sessions, returns a
// stub that always reports active=true (idle=0) — see bae64-mvp.md "Linux
// presence is X11 only" decision.
func New() Source {
	if os.Getenv("WAYLAND_DISPLAY") != "" && os.Getenv("DISPLAY") == "" {
		return linuxSource{fallback: true}
	}
	return linuxSource{}
}

func (s linuxSource) IdleSeconds() (int, error) {
	if s.fallback {
		return 0, nil
	}
	x, err := xgb.NewConn()
	if err != nil {
		return 0, fmt.Errorf("xgb connect: %w", err)
	}
	defer x.Close()
	if err := screensaver.Init(x); err != nil {
		return 0, fmt.Errorf("screensaver init: %w", err)
	}
	root := xproto.Setup(x).DefaultScreen(x).Root
	info, err := screensaver.QueryInfo(x, xproto.Drawable(root)).Reply()
	if err != nil {
		return 0, fmt.Errorf("query screensaver: %w", err)
	}
	// MsSinceUserInput is milliseconds since the last X input event.
	return int(info.MsSinceUserInput / 1000), nil
}
