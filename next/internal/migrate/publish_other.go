//go:build !darwin && !linux && !windows

package migrate

import "errors"

func publish(stage, destination string) error {
	return errors.New("exclusive profile import is unavailable on this platform")
}
