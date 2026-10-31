package service

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func loadStrmManifest(dbPath string, localPath string) (strmManifest, error) {
	db, err := openStrmManifestDB(dbPath)
	if err != nil {
		return strmManifest{}, err
	}
	defer func() { _ = db.Close() }()

	manifest := strmManifest{}
	if err := db.QueryRow(
		`SELECT pan_path FROM strm_manifests WHERE local_path = ?`,
		strmPathKey(localPath),
	).Scan(&manifest.PanPath); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return strmManifest{}, nil
		}
		return strmManifest{}, err
	}
	rows, err := db.Query(
		`SELECT rel_path FROM strm_manifest_files WHERE local_path = ? ORDER BY rel_path`,
		strmPathKey(localPath),
	)
	if err != nil {
		return strmManifest{}, err
	}
	for rows.Next() {
		var relPath string
		if err := rows.Scan(&relPath); err != nil {
			_ = rows.Close()
			return strmManifest{}, err
		}
		manifest.Files = append(manifest.Files, relPath)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return strmManifest{}, err
	}
	_ = rows.Close()

	rows, err = db.Query(
		`SELECT dir_path, dir_id, updated_at, COALESCE(signature, '') FROM strm_manifest_dirs WHERE local_path = ? ORDER BY dir_path`,
		strmPathKey(localPath),
	)
	if err != nil {
		return strmManifest{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var dir strmManifestDir
		if err := rows.Scan(&dir.Path, &dir.ID, &dir.UpdatedAt, &dir.Signature); err != nil {
			return strmManifest{}, err
		}
		manifest.Dirs = append(manifest.Dirs, dir)
	}
	return manifest, rows.Err()
}

func saveStrmManifest(dbPath string, localPath string, manifest strmManifest) error {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return err
	}
	db, err := openStrmManifestDB(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	normalizedLocalPath := strmPathKey(localPath)
	if _, err := tx.Exec(
		`INSERT INTO strm_manifests(local_path, pan_path) VALUES(?, ?)
		 ON CONFLICT(local_path) DO UPDATE SET pan_path = excluded.pan_path`,
		normalizedLocalPath,
		p115.CleanPath(manifest.PanPath),
	); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM strm_manifest_files WHERE local_path = ?`, normalizedLocalPath); err != nil {
		_ = tx.Rollback()
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO strm_manifest_files(local_path, rel_path) VALUES(?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	for _, relPath := range manifest.Files {
		if _, err := stmt.Exec(normalizedLocalPath, relPath); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			return err
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM strm_manifest_dirs WHERE local_path = ?`, normalizedLocalPath); err != nil {
		_ = tx.Rollback()
		return err
	}
	dirStmt, err := tx.Prepare(`INSERT INTO strm_manifest_dirs(local_path, dir_path, dir_id, updated_at, signature) VALUES(?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	for _, dir := range sortedManifestDirs(strmManifestDirMap(manifest.Dirs)) {
		if strings.TrimSpace(dir.Path) == "" || strings.TrimSpace(dir.ID) == "" {
			continue
		}
		if _, err := dirStmt.Exec(normalizedLocalPath, dir.Path, dir.ID, dir.UpdatedAt, dir.Signature); err != nil {
			_ = dirStmt.Close()
			_ = tx.Rollback()
			return err
		}
	}
	if err := dirStmt.Close(); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	legacyPath := filepath.Join(localPath, ".flowpan-strm-manifest.json")
	_ = os.Remove(legacyPath)
	return nil
}

func sortedManifestFiles(expected map[string]bool) []string {
	files := make([]string, 0, len(expected))
	for relPath := range expected {
		files = append(files, relPath)
	}
	sort.Strings(files)
	return files
}

func strmManifestDirMap(dirs []strmManifestDir) map[string]strmManifestDir {
	set := make(map[string]strmManifestDir, len(dirs))
	for _, dir := range dirs {
		dir.Path = strings.TrimSpace(dir.Path)
		if dir.Path == "" {
			continue
		}
		set[dir.Path] = dir
	}
	return set
}

func sortedManifestDirs(dirs map[string]strmManifestDir) []strmManifestDir {
	keys := make([]string, 0, len(dirs))
	for path := range dirs {
		keys = append(keys, path)
	}
	sort.Strings(keys)
	out := make([]strmManifestDir, 0, len(keys))
	for _, path := range keys {
		dir := dirs[path]
		dir.Path = path
		out = append(out, dir)
	}
	return out
}

func mergeManifestFiles(existing []string, remove map[string]bool, add map[string]bool) []string {
	set := map[string]bool{}
	for _, relPath := range existing {
		if !remove[relPath] {
			set[relPath] = true
		}
	}
	for relPath := range add {
		set[relPath] = true
	}
	return sortedManifestFiles(set)
}

func openStrmManifestDB(dbPath string) (*sql.DB, error) {
	db, err := core.OpenSQLiteDB(dbPath, core.SQLiteBusyNormalMS)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS strm_manifests (
			local_path TEXT PRIMARY KEY,
			pan_path TEXT NOT NULL
		);
                CREATE TABLE IF NOT EXISTS strm_manifest_files (
                        local_path TEXT NOT NULL,
                        rel_path TEXT NOT NULL,
                        PRIMARY KEY(local_path, rel_path)
                );
                CREATE TABLE IF NOT EXISTS strm_manifest_dirs (
                        local_path TEXT NOT NULL,
                        dir_path TEXT NOT NULL,
                        dir_id TEXT NOT NULL,
                        updated_at TEXT NOT NULL,
                        signature TEXT NOT NULL DEFAULT '',
                        PRIMARY KEY(local_path, dir_path)
                );
        `); err != nil {
		_ = db.Close()
		return nil, err
	}
	_, _ = db.Exec(`ALTER TABLE strm_manifest_dirs ADD COLUMN signature TEXT NOT NULL DEFAULT ''`)
	return db, nil
}

func strmRelativePath(root string, filename string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	absFile, err := filepath.Abs(filename)
	if err != nil {
		return "", err
	}
	relPath, err := filepath.Rel(absRoot, absFile)
	if err != nil {
		return "", err
	}
	return normalizeManifestRelativePath(relPath)
}

func manifestFilePath(root string, relPath string) (string, error) {
	normalized, err := normalizeManifestRelativePath(relPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(normalized)), nil
}

func normalizeManifestRelativePath(relPath string) (string, error) {
	normalized := filepath.ToSlash(filepath.Clean(strings.TrimSpace(relPath)))
	switch {
	case normalized == "", normalized == ".", normalized == "..":
		return "", errors.New("STRM manifest 路径无效")
	case strings.HasPrefix(normalized, "../"), strings.Contains(normalized, "/../"):
		return "", errors.New("STRM manifest 路径越界")
	case strings.HasPrefix(normalized, "/"):
		return "", errors.New("STRM manifest 路径必须是相对路径")
	}
	return normalized, nil
}

func pruneEmptyParents(root string, start string) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	current, err := filepath.Abs(start)
	if err != nil {
		return err
	}
	for {
		if current == absRoot {
			return nil
		}
		relPath, err := filepath.Rel(absRoot, current)
		if err != nil {
			return err
		}
		if relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
			return errors.New("目录清理路径越界")
		}
		err = os.Remove(current)
		if err != nil {
			if os.IsNotExist(err) {
				current = filepath.Dir(current)
				continue
			}
			entries, readErr := os.ReadDir(current)
			if readErr == nil && len(entries) > 0 {
				return nil
			}
			if os.IsNotExist(readErr) {
				current = filepath.Dir(current)
				continue
			}
			return err
		}
		current = filepath.Dir(current)
	}
}
