// Package wire holds the request and response types of the Gray Tasks API
// (design section 7): what the server decodes and encodes, and what a client
// imports to call it. It is not under internal/, so that the command-line
// client can import it, and it therefore imports nothing from internal/ and
// nothing that pulls in the database driver or the Postgres parser: only the
// standard library and github.com/google/uuid (TestWireImports).
//
// The conventions of section 7.1:
//
//   - Member names are snake_case. Ids are UUID strings.
//   - A calendar date is a Date, "YYYY-MM-DD", and a time of day is a
//     TimeOfDay, "HH:MM". Neither carries a time zone: both are read in the
//     user's time zone.
//   - A timestamp is a time.Time, RFC 3339. The server converts every
//     timestamp to UTC before it encodes a response, so responses end in Z.
//   - Every member of a response is present: null when it has no value, and
//     [] rather than null for an empty list.
//   - A patch type's fields are Optional, which tells a member that is absent
//     from one that is null and from one with a value. Each such field is
//     tagged omitzero, so that encoding a patch leaves out what is absent.
//   - A create request's optional members, and those of the other requests
//     with optional members, are pointers or slices tagged omitzero: nil is
//     left out when encoded, so a client never sends null for a member it
//     did not set, and the server reads an absent member and a null one
//     alike. Responses tag nothing omitzero: every member is present.
package wire

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Optional is a member of a patch: absent (Set false), null (Set and Null),
// or a value (Set, not Null, and Value). Only an absent member leaves a field
// alone; whether null is allowed is the field's own rule.
//
// It decodes itself: encoding/json calls UnmarshalJSON only for a member that
// is present, null included, so a member that is absent stays the zero
// Optional. Encoding writes null for an absent or null Optional, so a field
// of this type must be tagged omitzero, which calls IsZero and leaves an
// absent member out; otherwise an absent member would encode as null and
// decode as one.
type Optional[T any] struct {
	// Set is true when the member was present, null or not.
	Set bool
	// Null is true when the member was present and null.
	Null bool
	// Value is the member's value when Set is true and Null is false, and
	// T's zero value otherwise.
	Value T
}

// Some is a present, non-null Optional holding v.
func Some[T any](v T) Optional[T] {
	return Optional[T]{Set: true, Value: v}
}

// Null is a present, null Optional.
func Null[T any]() Optional[T] {
	return Optional[T]{Set: true, Null: true}
}

// IsZero reports whether o is absent. encoding/json's omitzero calls it.
func (o Optional[T]) IsZero() bool { return !o.Set }

// MarshalJSON encodes a value as T encodes, and an absent or null Optional
// as null.
func (o Optional[T]) MarshalJSON() ([]byte, error) {
	if !o.Set || o.Null {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// UnmarshalJSON decodes one JSON value: null, or a value of T. It is strict:
// data must be exactly one JSON value, with nothing after it. White space
// around the value is allowed, as encoding/json allows it.
func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		*o = Optional[T]{Set: true, Null: true}
		return nil
	}
	var v T
	// json.Unmarshal itself refuses anything after the value.
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*o = Optional[T]{Set: true, Value: v}
	return nil
}

// Date is a calendar date with no time zone, such as a task's due date: on
// the wire "YYYY-MM-DD", and in Postgres a date. It is read in the user's
// time zone, which it does not carry.
//
// Its year is from 1 to 9999. The zero Date is not a date: encoding it, or
// sending it to Postgres, is an error. Make one with NewDate or ParseDate.
type Date struct {
	year  int
	month time.Month
	day   int
}

var errDate = errors.New("wire: a date must be a real calendar day written YYYY-MM-DD, with a year from 0001 to 9999")

// NewDate returns the date year-month-day, or an error if there is no such
// day or the year is not from 1 to 9999.
func NewDate(year int, month time.Month, day int) (Date, error) {
	if year < 1 || year > 9999 || month < time.January || month > time.December ||
		day < 1 || day > daysIn(year, month) {
		return Date{}, errDate
	}
	return Date{year: year, month: month, day: day}, nil
}

// daysIn is the number of days in month of year.
func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// ParseDate reads a date written exactly YYYY-MM-DD: four, two and two ASCII
// digits joined by hyphens, naming a real calendar day. Anything else is
// refused: 2026-2-3, 2026-02-30, a sign, white space, a time or a zone.
func ParseDate(s string) (Date, error) {
	if len(s) != len("2006-01-02") || s[4] != '-' || s[7] != '-' {
		return Date{}, errDate
	}
	y, ok1 := digits(s[0:4])
	m, ok2 := digits(s[5:7])
	d, ok3 := digits(s[8:10])
	if !ok1 || !ok2 || !ok3 {
		return Date{}, errDate
	}
	return NewDate(y, time.Month(m), d)
}

// digits reads s, which must be ASCII digits only, as a decimal number.
func digits(s string) (int, bool) {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

// IsZero reports whether d is the zero Date, which is not a date.
func (d Date) IsZero() bool { return d == Date{} }

// Year, Month and Day are d's parts, and String is d as "YYYY-MM-DD".
func (d Date) Year() int         { return d.year }
func (d Date) Month() time.Month { return d.month }
func (d Date) Day() int          { return d.day }
func (d Date) String() string    { return fmt.Sprintf("%04d-%02d-%02d", d.year, d.month, d.day) }

// Time is midnight UTC at the start of d, the form internal/rules computes
// with.
func (d Date) Time() time.Time {
	return time.Date(d.year, d.month, d.day, 0, 0, 0, 0, time.UTC)
}

// MarshalJSON encodes d as "YYYY-MM-DD". The zero Date is an error.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return nil, errors.New("wire: the zero Date is not a date")
	}
	return json.Marshal(d.String())
}

// UnmarshalJSON decodes a JSON string as ParseDate reads it. null is refused:
// a member that may be null is a *Date or an Optional[Date], which handle
// null themselves.
func (d *Date) UnmarshalJSON(data []byte) error {
	var s string
	if err := unmarshalString(data, &s); err != nil {
		return err
	}
	v, err := ParseDate(s)
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// Value sends d to Postgres as the text "YYYY-MM-DD", which Postgres reads
// as a date whatever the session's DateStyle. It is database/sql/driver's
// Valuer, which pgx honours; a nil *Date is sent as NULL.
func (d Date) Value() (driver.Value, error) {
	if d.IsZero() {
		return nil, errors.New("wire: the zero Date is not a date")
	}
	return d.String(), nil
}

// Scan reads a Postgres date: a time.Time, which is what pgx hands a
// database/sql Scanner for a date, or the text "YYYY-MM-DD". NULL is an
// error; scan a nullable date into a *Date, which pgx sets to nil for NULL.
func (d *Date) Scan(src any) error {
	var (
		v   Date
		err error
	)
	switch s := src.(type) {
	case time.Time:
		v, err = NewDate(s.Date())
	case string:
		v, err = ParseDate(s)
	case []byte:
		v, err = ParseDate(string(s))
	case nil:
		return errors.New("wire: cannot scan NULL into a Date; scan into a *Date")
	default:
		return fmt.Errorf("wire: cannot scan %T into a Date", src)
	}
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// TimeOfDay is a time of day to the minute with no time zone, such as a
// task's due time: on the wire "HH:MM", from 00:00 to 23:59, and in Postgres
// a time. It is read in the user's time zone, which it does not carry. The
// zero TimeOfDay is midnight.
type TimeOfDay struct {
	hour, minute int
}

var errTimeOfDay = errors.New("wire: a time of day must be written HH:MM, from 00:00 to 23:59")

// NewTimeOfDay returns hour:minute, or an error unless hour is from 0 to 23
// and minute from 0 to 59.
func NewTimeOfDay(hour, minute int) (TimeOfDay, error) {
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return TimeOfDay{}, errTimeOfDay
	}
	return TimeOfDay{hour: hour, minute: minute}, nil
}

// ParseTimeOfDay reads a time written exactly HH:MM: two and two ASCII
// digits joined by a colon, from 00:00 to 23:59. Anything else is refused:
// 9:30, 24:00, seconds, a zone or white space.
func ParseTimeOfDay(s string) (TimeOfDay, error) {
	if len(s) != len("15:04") || s[2] != ':' {
		return TimeOfDay{}, errTimeOfDay
	}
	h, ok1 := digits(s[0:2])
	m, ok2 := digits(s[3:5])
	if !ok1 || !ok2 {
		return TimeOfDay{}, errTimeOfDay
	}
	return NewTimeOfDay(h, m)
}

// Hour and Minute are t's parts.
func (t TimeOfDay) Hour() int      { return t.hour }
func (t TimeOfDay) Minute() int    { return t.minute }
func (t TimeOfDay) String() string { return fmt.Sprintf("%02d:%02d", t.hour, t.minute) }

// MarshalJSON encodes t as "HH:MM".
func (t TimeOfDay) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.String())
}

// UnmarshalJSON decodes a JSON string as ParseTimeOfDay reads it. null is
// refused, as for Date.
func (t *TimeOfDay) UnmarshalJSON(data []byte) error {
	var s string
	if err := unmarshalString(data, &s); err != nil {
		return err
	}
	v, err := ParseTimeOfDay(s)
	if err != nil {
		return err
	}
	*t = v
	return nil
}

// Value sends t to Postgres as the text "HH:MM", which Postgres reads as a
// time. A nil *TimeOfDay is sent as NULL.
func (t TimeOfDay) Value() (driver.Value, error) {
	return t.String(), nil
}

// Scan reads a Postgres time, which pgx hands a database/sql Scanner as text:
// "HH:MM:SS", with a fraction of a second when there is one. Seconds are
// dropped, since the server only ever stores whole minutes; 24:00:00, which
// Postgres allows and a TimeOfDay cannot hold, is an error. NULL is an error;
// scan a nullable time into a *TimeOfDay.
func (t *TimeOfDay) Scan(src any) error {
	var s string
	switch v := src.(type) {
	case string:
		s = v
	case []byte:
		s = string(v)
	case nil:
		return errors.New("wire: cannot scan NULL into a TimeOfDay; scan into a *TimeOfDay")
	default:
		return fmt.Errorf("wire: cannot scan %T into a TimeOfDay", src)
	}
	// "HH:MM" itself, or "HH:MM:" followed by the seconds.
	if len(s) > len("15:04") {
		if s[5] != ':' {
			return errTimeOfDay
		}
		s = s[:5]
	}
	v, err := ParseTimeOfDay(s)
	if err != nil {
		return err
	}
	*t = v
	return nil
}

// unmarshalString decodes data, which must be one JSON string and nothing
// else, into s. null is refused.
func unmarshalString(data []byte, s *string) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("wire: null is not allowed here")
	}
	return json.Unmarshal(data, s)
}
