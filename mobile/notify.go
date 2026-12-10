package main

import (
	"context"
	"errors"

	"github.com/egoist/mygo"

	"github.com/coollabsio/jean/internal/core"
)

// The page sends a notification when a session finishes or waits for input
// (src/lib/session-notifications.ts). A tap on it opens the app.

type notificationArgs struct {
	Title string  `json:"title"`
	Body  *string `json:"body"`
}

var errNotificationsDenied = errors.New("Notifications are turned off for Jean. Turn them on in Settings > Notifications > Jean.")

func init() {
	core.CommandLocal("send_native_notification", func(_ context.Context, _ *core.Runtime, a notificationArgs) (any, error) {
		body := ""
		if a.Body != nil {
			body = *a.Body
		}
		err := mygo.NewNotification(mygo.NotificationOptions{Title: a.Title, Body: body}).Show()
		if errors.Is(err, mygo.ErrNotificationsDenied) {
			return nil, errNotificationsDenied
		}
		return nil, err
	})
}
