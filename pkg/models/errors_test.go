package models

import (
	"errors"
	"testing"
)

func TestErrorVariables(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected string
	}{
		{
			name:     "ErrNoMetadataFound has correct message",
			err:      ErrNoMetadataFound,
			expected: "no metadata found for query",
		},
		{
			name:     "ErrInvalidPath has correct message",
			err:      ErrInvalidPath,
			expected: "invalid audiobook path",
		},
		{
			name:     "ErrDestinationExists has correct message",
			err:      ErrDestinationExists,
			expected: "destination already exists",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err.Error() != tt.expected {
				t.Errorf("Error() = %q, want %q", tt.err.Error(), tt.expected)
			}
		})
	}
}

func TestErrorsAreDistinct(t *testing.T) {
	// Verify all error variables are distinct
	allErrors := []error{
		ErrNoMetadataFound,
		ErrInvalidPath,
		ErrDestinationExists,
	}

	for i, err1 := range allErrors {
		for j, err2 := range allErrors {
			if i != j && errors.Is(err1, err2) {
				t.Errorf("Error %v should not match %v", err1, err2)
			}
		}
	}
}
