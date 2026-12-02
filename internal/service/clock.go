package service

import "time"

// Clock returns the current time. Services take it as a dependency so tests can fix the time.
type Clock func() time.Time

func clockOrDefault(c Clock) Clock {
	if c == nil {
		return time.Now
	}
	return c
}
