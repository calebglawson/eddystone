package database

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Day is a calendar day with no time or zone: a DATE column, YYYY-MM-DD in JSON.
// The embedded time is midnight UTC, so Format, Before and After work on it as on time.Time.
type Day struct{ time.Time }

const dateLayout = "2006-01-02"

// ErrDateFormat is returned for a JSON date that isn't YYYY-MM-DD.
var ErrDateFormat = errors.New("dates must be YYYY-MM-DD")

// NewDay is the day t falls on in its own zone.
func NewDay(t time.Time) Day {
	return Day{time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)}
}

// ParseDay reads YYYY-MM-DD.
func ParseDay(s string) (Day, error) {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return Day{}, ErrDateFormat
	}
	return Day{t}, nil
}

func (d Day) String() string { return d.Format(dateLayout) }

func (d Day) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

func (d *Day) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return ErrDateFormat
	}
	p, err := ParseDay(s)
	if err != nil {
		return err
	}
	*d = p
	return nil
}

func (d *Day) Scan(src any) error {
	t, ok := src.(time.Time)
	if !ok {
		return fmt.Errorf("date: cannot scan %T", src)
	}
	*d = NewDay(t)
	return nil
}

func (d Day) Value() (driver.Value, error) { return d.Time, nil }

// timePtr converts for jet's generated models, which use *time.Time.
func timePtr(d *Day) *time.Time {
	if d == nil {
		return nil
	}
	return &d.Time
}

// Clock is a time of day on the user's clock, with no date or zone: "HH:MM" in JSON
// and in its text column. It sits beside a Day that it refines.
type Clock string

// ErrClockFormat is returned for a time that isn't HH:MM.
var ErrClockFormat = errors.New("times must be HH:MM (24-hour)")

// ParseClock reads HH:MM or H:MM, 24-hour.
func ParseClock(s string) (Clock, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return "", ErrClockFormat
	}
	return Clock(t.Format("15:04")), nil
}

func (c *Clock) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return ErrClockFormat
	}
	p, err := ParseClock(s)
	if err != nil {
		return err
	}
	*c = p
	return nil
}

func (c *Clock) Scan(src any) error {
	switch v := src.(type) {
	case string:
		*c = Clock(v)
	case []byte:
		*c = Clock(v)
	default:
		return fmt.Errorf("clock: cannot scan %T", src)
	}
	return nil
}

func (c Clock) Value() (driver.Value, error) { return string(c), nil }

// At is the moment day at c happens in loc.
func (c Clock) At(day Day, loc *time.Location) time.Time {
	t, _ := time.Parse("15:04", string(c))
	return time.Date(day.Year(), day.Month(), day.Day(), t.Hour(), t.Minute(), 0, 0, loc)
}

// clockOn keeps a time only when there is a date for it to refine.
func clockOn(d *Day, c *Clock) *Clock {
	if d == nil {
		return nil
	}
	return c
}

// clockPtr converts for jet's generated models, which use *string.
func clockPtr(c *Clock) *string {
	if c == nil {
		return nil
	}
	s := string(*c)
	return &s
}
