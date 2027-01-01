//go:build !windows

package startup

import "errors"

func write(path, exe, args, about string) error { return errors.ErrUnsupported }
func turnedOff(string) bool                     { return false }
func turnOn(string)                             {}
