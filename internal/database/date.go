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
