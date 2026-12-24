package framework

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
	"google.golang.org/protobuf/proto"
)

// The pace of a Wait's reads, and how long it waits at most, unless the
// Wait says otherwise.
const (
	waitInterval    = time.Second
	waitMaxInterval = 10 * time.Second
	waitTimeout     = time.Hour
)

// A Wait is how an update that answers with the resource, rather than with
// an operation, is waited for: the resource is read until it leaves the
// state the change holds it in, such as a cluster's UPDATING while its
// control plane is upgraded.
type Wait[P proto.Message] struct {
	// State returns the resource's state, by its name in the API: While is
	// the one it has while it changes, and Until the one it ends in.
	State        func(P) string
	While, Until string
	// Reason returns why the change takes long or failed; empty otherwise.
	Reason func(P) string

	// Interval is the pause before the first read, which doubles up to
	// MaxInterval; Timeout is how long to wait at most. Zero takes the
	// default.
	Interval, MaxInterval, Timeout time.Duration
}

// wait reads the resource with get until got, the update's answer, has left
// the state While. It returns the resource as it was last read, also with an
// error: the change was made, whether or not it is done.
func (w *Wait[P]) wait(ctx context.Context, got P, get func(context.Context) (P, error)) (P, error) {
	if w.State(got) != w.While {
		return got, nil
	}
	orDefault := func(d, fallback time.Duration) time.Duration {
		if d == 0 {
			return fallback
		}
		return d
	}
	interval, maxInterval := orDefault(w.Interval, waitInterval), orDefault(w.MaxInterval, waitMaxInterval)
	timeout := orDefault(w.Timeout, waitTimeout)
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	reported := ""
	for w.State(got) == w.While {
		// The API gives a reason once the change takes long.
		if reason := w.Reason(got); reason != reported {
			reported = reason
			if reason != "" {
				tflog.Warn(ctx, "Still "+w.While, map[string]any{"state_reason": reason})
			}
		}
		select {
		case <-ctx.Done():
			return got, w.unfinished(got, "Stopped waiting while it was "+w.While, ctx.Err())
		case <-deadline.C:
			return got, w.unfinished(got, fmt.Sprintf("It is still %s after %s", w.While, timeout), nil)
		case <-time.After(interval):
		}
		interval = min(2*interval, maxInterval)
		next, err := get(ctx)
		if err != nil {
			return got, w.unfinished(got, "Couldn't read it while it was "+w.While, err)
		}
		got = next
	}
	if state := w.State(got); state != w.Until {
		return got, w.unfinished(got, fmt.Sprintf("It is %s, not %s", state, w.Until), nil)
	}
	return got, nil
}

// unfinished is the error of a change that was made but not seen done.
func (w *Wait[P]) unfinished(got P, what string, err error) error {
	if reason := w.Reason(got); reason != "" {
		what += ": " + reason
	}
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return fmt.Errorf("%s", what)
}
