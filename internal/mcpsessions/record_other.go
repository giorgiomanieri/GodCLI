//go:build !windows

package mcpsessions

import (
	"context"
	"errors"
	"time"
)

func recordOutput(context.Context, time.Duration) ([]byte, error) {
	return nil, errors.New("this works only on Windows")
}
