// Package decodeerr describes a decode failure without quoting the input.
// Decode errors of encoding/json, time and the CloudEvents SDK copy payload
// values (the SDK copies the whole body) into their text, which would then
// reach logs, span statuses and dead-letter headers.
package decodeerr

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Describe names the kind and place of err, never a value from the input.
func Describe(err error) string {
	var syntax *json.SyntaxError
	var mismatch *json.UnmarshalTypeError
	var stamp *time.ParseError
	switch {
	case errors.As(err, &syntax):
		return fmt.Sprintf("invalid JSON at byte %d", syntax.Offset)
	case errors.As(err, &mismatch):
		return fmt.Sprintf("JSON value of the wrong type for %s at byte %d", mismatch.Type, mismatch.Offset)
	case errors.As(err, &stamp):
		return "invalid timestamp"
	default:
		return fmt.Sprintf("does not decode (%T)", err)
	}
}
