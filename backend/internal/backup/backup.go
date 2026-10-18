// Package backup writes a consistent, self-contained snapshot of a Nook
// instance -- the SQLite database plus the uploads directory -- into one
// .tar.gz file, and prunes old snapshots.
//
// Safe to run while the server is up: the database is copied with
// SQLite's VACUUM INTO, which reads inside one transaction, so the
// snapshot is consistent even under concurrent writes (copying the .db
// file directly could catch it mid-write and miss the WAL).
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // checkSnapshot opens the copy
)

const filePrefix = "nook-backup-"

// Create writes <dir>/nook-backup-<local timestamp>.tar.gz containing
// nook.db and uploads/..., and returns its path. The file is written
// under a temporary name and renamed only once complete, so a crash
// never leaves a truncated archive that looks like a real backup.
//
// Every backup is checked before it counts: the snapshot must pass
// PRAGMA integrity_check, and every upload the snapshot refers to must
// be in the archive. A file deleted between the snapshot and the copy
// (a replaced cover) gets one retry; if files are still missing the
// archive is kept but Create returns ErrIncomplete, so the run fails
// loudly instead of leaving a recovery point that silently lacks files.
func Create(ctx context.Context, conn *sql.DB, uploadsDir, dir string, now time.Time) (string, error) {
	path, missing, err := create(ctx, conn, uploadsDir, dir, now)
	if err == nil && len(missing) > 0 {
		os.Remove(path)
		path, missing, err = create(ctx, conn, uploadsDir, dir, now)
	}
	if err == nil && len(missing) > 0 {
		return path, fmt.Errorf("%w: %s lacks %d referenced upload(s), e.g. %s", ErrIncomplete, path, len(missing), missing[0])
	}
	return path, err
}

// ErrIncomplete: the archive was written but lacks files the database refers to.
var ErrIncomplete = errors.New("backup incomplete")

func create(ctx context.Context, conn *sql.DB, uploadsDir, dir string, now time.Time) (string, []string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, fmt.Errorf("backup dir: %w", err)
	}
	tmpDir, err := os.MkdirTemp(dir, ".tmp-")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(tmpDir)

	dbCopy := filepath.Join(tmpDir, "nook.db")
	if _, err := conn.ExecContext(ctx, `VACUUM INTO ?;`, dbCopy); err != nil {
		return "", nil, fmt.Errorf("snapshot database: %w", err)
	}
	referenced, err := checkSnapshot(ctx, dbCopy)
	if err != nil {
		return "", nil, err
	}

	// Local time (the container's TZ, Europe/Budapest in the shipped
	// .env), so the name matches the clock the user reads. Names still
	// sort chronologically for Prune, except within the one repeated
	// hour when DST ends; the nightly run at 03:30 never falls in it.
	name := filePrefix + now.Local().Format("20060102-150405") + ".tar.gz"
	final := filepath.Join(dir, name)
	partial := filepath.Join(tmpDir, name)
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", nil, err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	archived := map[string]bool{}
	if err := addFile(tw, dbCopy, "nook.db"); err != nil {
		f.Close()
		return "", nil, err
	}
	if uploadsDir != "" {
		if _, err := os.Stat(uploadsDir); err == nil {
			err = filepath.WalkDir(uploadsDir, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !d.Type().IsRegular() {
					return err
				}
				rel, err := filepath.Rel(uploadsDir, path)
				if err != nil {
					return err
				}
				archived[filepath.ToSlash(rel)] = true
				return addFile(tw, path, filepath.ToSlash(filepath.Join("uploads", rel)))
			})
			if err != nil {
				f.Close()
				return "", nil, fmt.Errorf("archive uploads: %w", err)
			}
		}
	}

	if err := tw.Close(); err != nil {
		f.Close()
		return "", nil, err
	}
	if err := gz.Close(); err != nil {
		f.Close()
		return "", nil, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return "", nil, err
	}
	if err := f.Close(); err != nil {
		return "", nil, err
	}
	if err := os.Rename(partial, final); err != nil {
		return "", nil, err
	}
	var missing []string
	for _, id := range referenced {
		if !archived[id] {
			missing = append(missing, id)
		}
	}
	return final, missing, nil
}

// checkSnapshot verifies the database copy and returns the upload file
// names (asset IDs) it refers to.
func checkSnapshot(ctx context.Context, path string) ([]string, error) {
	snap, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer snap.Close()
	var result string
	if err := snap.QueryRowContext(ctx, `PRAGMA integrity_check;`).Scan(&result); err != nil || result != "ok" {
		return nil, fmt.Errorf("snapshot integrity check: %q %v", result, err)
	}
	rows, err := snap.QueryContext(ctx, `
		SELECT id FROM page_covers UNION ALL
		SELECT id FROM page_images UNION ALL
		SELECT id FROM page_attachments;`)
	if err != nil {
		return nil, fmt.Errorf("snapshot uploads: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func addFile(tw *tar.Writer, path, name string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	hdr := &tar.Header{Name: name, Mode: 0o600, Size: info.Size(), ModTime: info.ModTime()}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	// Exactly the size in the header: a file still growing (an upload in
	// progress) would otherwise fail the whole backup with ErrWriteTooLong.
	_, err = io.CopyN(tw, f, info.Size())
	return err
}

// Prune deletes all but the newest keep backups in dir and returns the
// paths it removed. keep < 1 deletes nothing.
func Prune(dir string, keep int) ([]string, error) {
	if keep < 1 {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), filePrefix) && strings.HasSuffix(e.Name(), ".tar.gz") {
			names = append(names, e.Name())
		}
	}
	// The timestamp in the name sorts chronologically.
	sort.Strings(names)
	var removed []string
	for len(names) > keep {
		p := filepath.Join(dir, names[0])
		if err := os.Remove(p); err != nil {
			return removed, err
		}
		removed = append(removed, p)
		names = names[1:]
	}
	return removed, nil
}
