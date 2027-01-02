package signers

import (
	"errors"
	"fmt"
	"io/fs"

	"go.farcloser.world/filesystem"
	"go.farcloser.world/xos"
)

// filePermissions is the mode asked for the file written, before the umask:
// readable by all, as a tracked file is.
const filePermissions = 0o644

// Load reads the allowed-signers file at path. A file that is not there is
// an empty list: the first key added creates it.
func Load(path string) (List, error) {
	data, err := xos.ReadFile(path) // #nosec G304 -- the file the caller designates, the command's contract.
	if errors.Is(err, fs.ErrNotExist) {
		return List{}, nil
	}

	if err != nil {
		return List{}, fmt.Errorf("reading %s: %w", path, err)
	}

	list, err := Parse(string(data))
	if err != nil {
		return List{}, fmt.Errorf("%s: %w", path, err)
	}

	return list, nil
}

// Save writes the list to path whole: a reader finds the old file or the new
// one, never part of either.
func Save(path string, list List) error {
	// #nosec G306 -- public keys in a tracked file: readable by all, by design.
	if err := filesystem.WriteFile(path, []byte(list.String()), filePermissions); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}

	return nil
}
