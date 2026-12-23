package apperr

import (
	"errors"
	"maps"
	"slices"
	"strings"
)

var (
	ErrNotFound        = errors.New("not found")
	ErrWrongMethod     = errors.New("wrong method")
	ErrConflict        = errors.New("conflict")
	ErrUnauthenticated = errors.New("unauthenticated")
)

type ValidationError struct {
	Fields map[string]string
}

// Add records a problem into the field
func (v *ValidationError) Add(field, problem string) {
	if v.Fields == nil {
		v.Fields = make(map[string]string)
	}
	v.Fields[field] = problem
}

// Err returns v if any field is invalid, and nil otherwise. Always return
// Err(), never v itself: a nil *ValidationError inside an error isn't nil.
func (v *ValidationError) Err() error {
	if len(v.Fields) == 0 {
		return nil
	}
	return v
}

func (v *ValidationError) Error() string {
	fields := slices.Sorted(maps.Keys(v.Fields))
	return "invalid input: " + strings.Join(fields, ", ")
}

type RuleError struct {
	Code    string
	Message string
}

func NewRule(code, message string) *RuleError {
	return &RuleError{
		Code:    code,
		Message: message,
	}
}

func (r *RuleError) Error() string {
	return r.Message
}
