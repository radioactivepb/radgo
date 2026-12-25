// Package dbusreply lets a package of this module learn which connection
// answered a call made with sys/dbus's Client.Call, without a name for
// it in that package's API.
package dbusreply

import "context"

type key struct{}

// WithSender returns a context under which Client.Call stores in *sender
// the unique name of the connection whose reply it returns. *sender is
// set by the time Call returns a reply, an error reply among them, and
// left alone when Call gives up without one.
func WithSender(ctx context.Context, sender *string) context.Context {
	return context.WithValue(ctx, key{}, sender)
}

// Sender returns the pointer WithSender put in ctx, or nil.
func Sender(ctx context.Context) *string {
	p, _ := ctx.Value(key{}).(*string)
	return p
}
