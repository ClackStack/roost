//go:build !unix

package config

import (
	"errors"
	"os"
)

func preserveOwner(*os.File, os.FileInfo) error {
	return errors.New("preserving config ownership is not supported on this platform")
}
