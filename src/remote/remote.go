package remote

import (
	"io"

	"github.com/mateussouzaweb/safeguard/src/repository"
)

// Remote mirrors the selected local files to off-site storage and retrieves them.
type Remote interface {
	Upload(mirror repository.Mirror, output io.Writer) error
	Download(mirror repository.Mirror, output io.Writer) error
}
