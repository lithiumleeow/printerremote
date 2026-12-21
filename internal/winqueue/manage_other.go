//go:build !windows

package winqueue

import "errors"

func Manage(q Queue, remove bool) error { return errors.New("仅支持 Windows") }
