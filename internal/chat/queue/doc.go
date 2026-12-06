// Package queue is the session message queue shared by every client
// (desktop and web), its drains into send_chat_message and into live turns
// (queue steering), chat-to-chat delegation reports, and ScheduleWakeup.
// It implements backend.Queue. See internal/chat/backend/doc.go for its
// scope.
package queue
