package framework

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/wrapperspb"
)

// A wait that isn't seen done answers with the resource as last read, and
// says why.
func TestAWaitThatIsNotSeenDone(t *testing.T) {
	// The message's value is the resource's state.
	wait := &Wait[*wrapperspb.StringValue]{
		State:    (*wrapperspb.StringValue).GetValue,
		While:    "UPDATING",
		Until:    "RUNNING",
		Reason:   func(*wrapperspb.StringValue) string { return "slow" },
		Interval: time.Millisecond,
		Timeout:  20 * time.Millisecond,
	}
	updating := wrapperspb.String("UPDATING")
	still := func(context.Context) (*wrapperspb.StringValue, error) { return updating, nil }
	lost := errors.New("connection lost")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	for _, tc := range []struct {
		name string
		ctx  context.Context
		get  func(context.Context) (*wrapperspb.StringValue, error)
		want string
	}{
		{"timed out", context.Background(), still, "It is still UPDATING after 20ms: slow"},
		{"canceled", canceled, still, "Stopped waiting while it was UPDATING: slow: context canceled"},
		{"unreadable", context.Background(), func(context.Context) (*wrapperspb.StringValue, error) { return nil, lost }, "Couldn't read it while it was UPDATING: slow: connection lost"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := wait.wait(tc.ctx, updating, tc.get)
			if got != updating {
				t.Errorf("the resource is %v, not the one last read", got)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the error is %v, not %q", err, tc.want)
			}
		})
	}
}
