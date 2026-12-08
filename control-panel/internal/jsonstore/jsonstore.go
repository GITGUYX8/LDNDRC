// Package jsonstore persists a whole in-memory value to a JSON file with an
// atomic replace.
//
// The session and node stores rewrite their entire map on every mutation, so
// the live file is re-encoded from scratch each time. A plain write to the
// live path truncates it first: a crash, a full disk, or a serialisation
// failure part-way through leaves a truncated, unparsable database behind,
// and the panel refuses to boot on a corrupt file (starting empty would
// orphan live workloads). Writing the new bytes to a temp file in the same
// directory and renaming it over the target makes the swap atomic on POSIX:
// readers and the next boot observe either the complete old file or the
// complete new one, never a torn write.
package jsonstore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Save atomically replaces path with the JSON encoding of v. The parent
// directory is created if needed, the data is written to a temp file beside
// the target (same filesystem, so the rename is atomic), fsynced, and then
// renamed into place with 0600 permissions. Any failure removes the temp file
// and leaves the previous file untouched.
//
// The encoding is the indented (two-space) form used by the stores' existing
// files, followed by a trailing newline. Callers pass their own envelope
// struct so field names and order stay exactly what they marshalled before.
func Save(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	// Remove the temp file unless the rename below succeeded.
	committed := false
	defer func() {
		if !committed {
			os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	enc := json.NewEncoder(tmp)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	committed = true
	return nil
}

// Load reads path and decodes it into v.
//
// Errors pass through unwrapped so callers keep their existing semantics:
// os.PathError (including os.ErrNotExist, i.e. "absent file starts empty") is
// still distinguishable with os.IsNotExist/errors.As, and decode errors can be
// wrapped by the caller with its own "parse ... db" prefix so error texts stay
// unchanged.
func Load(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}
