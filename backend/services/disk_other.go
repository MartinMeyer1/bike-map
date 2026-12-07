//go:build !unix

package services

import "errors"

func diskSpace(string) (free, total int64, err error) {
	return 0, 0, errors.New("disk space is only read on unix")
}
