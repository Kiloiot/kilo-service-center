package federation

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

var errSideFailed = errors.New("side failed")

func TestStreamEndError(t *testing.T) {
	cases := map[string]struct {
		first, sibling, want error
	}{
		"first error wins":                    {first: errSideFailed, sibling: context.Canceled, want: errSideFailed},
		"clean first, failed sibling":         {first: nil, sibling: errSideFailed, want: errSideFailed},
		"clean first, cancelled sibling":      {first: nil, sibling: context.Canceled, want: nil},
		"clean first, wrapped cancel":         {first: nil, sibling: fmt.Errorf("recv: %w", context.Canceled), want: nil},
		"both clean":                          {first: nil, sibling: nil, want: nil},
		"first error kept over sibling error": {first: errSideFailed, sibling: errors.New("other"), want: errSideFailed},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, streamEndError(tc.first, tc.sibling))
		})
	}
}
