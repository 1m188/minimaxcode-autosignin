package notify

import (
	"context"
	"time"
)

// EventType categorizes a sign-in run outcome for notification formatting.
type EventType string

const (
	EventSigninSuccess EventType = "success"
	EventAlreadySigned EventType = "already_signed"
	EventAuthExpired   EventType = "auth_expired"
	EventError         EventType = "error"
)

// Message carries structured sign-in result details for notifiers.
type Message struct {
	AccountName   string
	Region        string
	Event         EventType
	DayNo         int
	Points        int
	StreakDays    int
	CreditBalance string
	ExpireAt      time.Time
	Detail        string
	Timestamp     time.Time
}

// Notifier sends sign-in notifications to an external channel.
type Notifier interface {
	Send(ctx context.Context, msg Message) error
}
