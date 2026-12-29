package network

import (
	"fmt"
	"io"
	"testing"
)

func TestCategorizeNetworkErrorEOF(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "EOF", err: io.EOF},
		{name: "unexpected EOF", err: io.ErrUnexpectedEOF},
		{name: "wrapped EOF", err: fmt.Errorf("request failed: %w", io.EOF)},
		{name: "wrapped unexpected EOF", err: fmt.Errorf("request failed: %w", io.ErrUnexpectedEOF)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CategorizeNetworkError(tt.err)
			if got.Type != ErrorTypeConnection {
				t.Fatalf("CategorizeNetworkError(%v).Type = %q, want %q", tt.err, got.Type, ErrorTypeConnection)
			}
			if !TransientNetworkErrorRetryConfig().ShouldRetry(tt.err) {
				t.Fatalf("TransientNetworkErrorRetryConfig should retry %v", tt.err)
			}
		})
	}
}
