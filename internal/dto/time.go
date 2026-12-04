package dto

import "time"

const (
	wibZoneName      = "WIB"
	wibOffsetFromUTC = 7 * time.Hour
)

// wib is Western Indonesia Time (+07:00); the contracts give times with this offset.
var wib = time.FixedZone(wibZoneName, int(wibOffsetFromUTC/time.Second))

// FormatTime writes a time in WIB (+07:00), as the contracts do; nil gives "".
func FormatTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.In(wib).Format(time.RFC3339)
}

// OptionalTime is FormatTime for nullable JSON fields.
func OptionalTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := FormatTime(t)
	return &s
}
