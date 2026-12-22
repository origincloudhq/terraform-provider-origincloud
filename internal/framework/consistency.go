package framework

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"go.origincloud.eu/sdk/core"
)

// tokenKey is the private state's key of the consistency token of the
// resource's last create, update or delete.
//
// The API answers a read from a replica, which only waits for the writes
// the read's token names, and each plan and apply is a new process: kept
// with the resource, the token makes the next read show its own writes.
const tokenKey = "consistency_token"

// withToken returns ctx with a token scope of the resource's own, apart
// from the client's and from other resources', holding the token stored
// keeps; and a function that records the token the scope holds by then in
// private. stored is nil for a resource that has none yet.
//
// The calls made with the context, and the operations they start, present
// the scope's token and put the answers' in its place. An answer without
// one leaves it. The recording function also drops a token the API refused,
// which the SDK took out of the scope.
func withToken(ctx context.Context, stored privateState, private privateWriter, diags *diag.Diagnostics) (context.Context, func()) {
	var token string
	if stored != nil {
		data, d := stored.GetKey(ctx, tokenKey)
		diags.Append(d...)
		// Unreadable, it is as good as none: a read without a token is only
		// possibly behind, and the next write replaces it.
		if len(data) > 0 && json.Unmarshal(data, &token) != nil {
			token = ""
		}
	}
	scope := new(core.TokenScope)
	scope.SetToken(token)
	return core.WithTokenScope(ctx, scope), func() {
		now := scope.Token()
		if now == token {
			return
		}
		var data []byte // nil removes the key
		if now != "" {
			data, _ = json.Marshal(now)
		}
		diags.Append(private.SetKey(ctx, tokenKey, data)...)
	}
}
