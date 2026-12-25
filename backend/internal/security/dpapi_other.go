//go:build !windows

package security

import "errors"

func dpapiProtect(data []byte) ([]byte, error) {
	return nil, errors.New("dpapi unavailable")
}

func dpapiUnprotect(data []byte) ([]byte, error) {
	return nil, errors.New("dpapi unavailable")
}
