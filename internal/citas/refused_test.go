package citas

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"modulo/kit/sale"
)

// A lost answer may hide a proposal SALE did register: only an explicit refusal frees the slot.
func TestOnlyARefusalDiscardsTheHold(t *testing.T) {
	cases := map[error]bool{
		&sale.RejectedError{Message: "no"}:                            true,
		fmt.Errorf("propose: %w", &sale.RejectedError{Message: "no"}): true,
		context.DeadlineExceeded:                                      false,
		errors.New("connection reset"):                                false,
	}
	for err, want := range cases {
		if got := refused(err); got != want {
			t.Errorf("refused(%v) = %v, want %v", err, got, want)
		}
	}
}
