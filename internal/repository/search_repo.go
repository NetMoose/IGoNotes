package repository

import (
	"context"
	"database/sql"
	"fmt"
)

// Text lives once in search_documents. The external-content indexes and their
// triggers are independent of the tree's replace-all lifecycle.
const searchSchema = `
CREATE TABLE search_roots (
 root_key TEXT PRIMARY KEY, path TEXT NOT NULL, revision INTEGER NOT NULL DEFAULT 0,
 initialized INTEGER NOT NULL DEFAULT 0, complete INTEGER NOT NULL DEFAULT 0, pass INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE search_documents (
 id INTEGER PRIMARY KEY, root_key TEXT NOT NULL REFERENCES search_roots(root_key),
 path TEXT NOT NULL, body TEXT NOT NULL, revision TEXT NOT NULL, seen INTEGER NOT NULL,
 UNIQUE(root_key,path)
);
CREATE VIRTUAL TABLE search_words USING fts5(body, content='search_documents', content_rowid='id', tokenize='unicode61 remove_diacritics 0');
CREATE VIRTUAL TABLE search_trigrams USING fts5(body, content='search_documents', content_rowid='id', tokenize='trigram');
CREATE TRIGGER search_insert AFTER INSERT ON search_documents BEGIN
 INSERT INTO search_words(rowid,body) VALUES(new.id,new.body);
 INSERT INTO search_trigrams(rowid,body) VALUES(new.id,new.body);
END;
CREATE TRIGGER search_delete AFTER DELETE ON search_documents BEGIN
 INSERT INTO search_words(search_words,rowid,body) VALUES('delete',old.id,old.body);
 INSERT INTO search_trigrams(search_trigrams,rowid,body) VALUES('delete',old.id,old.body);
END;
CREATE TRIGGER search_update AFTER UPDATE OF body ON search_documents BEGIN
 INSERT INTO search_words(search_words,rowid,body) VALUES('delete',old.id,old.body);
 INSERT INTO search_words(rowid,body) VALUES(new.id,new.body);
 INSERT INTO search_trigrams(search_trigrams,rowid,body) VALUES('delete',old.id,old.body);
 INSERT INTO search_trigrams(rowid,body) VALUES(new.id,new.body);
END;
`

type SearchRoot struct {
	Revision    int64
	Pass        int64
	Initialized bool
	Complete    bool
}
type SearchDocument struct{ Path, Body, Revision string }
type SearchRepository struct{ db *sql.DB }

func NewSearchRepository(db *sql.DB) *SearchRepository { return &SearchRepository{db} }

func (r *SearchRepository) EnsureRoot(ctx context.Context, key, path string) (SearchRoot, error) {
	_, err := r.db.ExecContext(ctx, `INSERT INTO search_roots(root_key,path) VALUES(?,?) ON CONFLICT(root_key) DO NOTHING`, key, path)
	if err != nil {
		return SearchRoot{}, err
	}
	return r.Root(ctx, key)
}
func (r *SearchRepository) Root(ctx context.Context, key string) (SearchRoot, error) {
	var v SearchRoot
	err := r.db.QueryRowContext(ctx, `SELECT revision,pass,initialized,complete FROM search_roots WHERE root_key=?`, key).Scan(&v.Revision, &v.Pass, &v.Initialized, &v.Complete)
	return v, err
}
func (r *SearchRepository) BeginPass(ctx context.Context, key string) (int64, error) {
	var pass int64
	err := r.db.QueryRowContext(ctx, `UPDATE search_roots SET pass=pass+1,complete=0 WHERE root_key=? RETURNING pass`, key).Scan(&pass)
	return pass, err
}

func (r *SearchRepository) Put(ctx context.Context, key, path, body, revision string, pass int64) (changed bool, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var old string
	err = tx.QueryRowContext(ctx, `SELECT revision FROM search_documents WHERE root_key=? AND path=?`, key, path).Scan(&old)
	if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	changed = err == sql.ErrNoRows || old != revision
	if changed {
		_, err = tx.ExecContext(ctx, `INSERT INTO search_documents(root_key,path,body,revision,seen) VALUES(?,?,?,?,?) ON CONFLICT(root_key,path) DO UPDATE SET body=excluded.body,revision=excluded.revision,seen=excluded.seen`, key, path, body, revision, pass)
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE search_roots SET revision=revision+1 WHERE root_key=?`, key)
		}
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE search_documents SET seen=? WHERE root_key=? AND path=?`, pass, key, path)
	}
	if err != nil {
		return false, err
	}
	return changed, tx.Commit()
}

func (r *SearchRepository) Delete(ctx context.Context, key, path string) error {
	return r.delete(ctx, key, path, nil)
}
func (r *SearchRepository) delete(ctx context.Context, key, path string, unseen *int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := `DELETE FROM search_documents WHERE root_key=? AND path=?`
	args := []any{key, path}
	if unseen != nil {
		query += ` AND seen<>?`
		args = append(args, *unseen)
	}
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE search_roots SET revision=revision+1 WHERE root_key=?`, key); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FinishPass deletes missing documents in bounded pages. The service keeps
// search unavailable and serializes its final catch-up/ready publication.
func (r *SearchRepository) FinishPass(ctx context.Context, key string, pass int64) error {
	for {
		rows, err := r.db.QueryContext(ctx, `SELECT path FROM search_documents WHERE root_key=? AND seen<>? ORDER BY path LIMIT 16`, key, pass)
		if err != nil {
			return err
		}
		var paths []string
		for rows.Next() {
			var path string
			if err = rows.Scan(&path); err != nil {
				rows.Close()
				return err
			}
			paths = append(paths, path)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(paths) == 0 {
			break
		}
		for _, path := range paths {
			if err = r.delete(ctx, key, path, &pass); err != nil {
				return err
			}
		}
	}
	_, err := r.db.ExecContext(ctx, `UPDATE search_roots SET initialized=1,complete=1 WHERE root_key=? AND pass=?`, key, pass)
	return err
}

func (r *SearchRepository) Candidates(ctx context.Context, key, words, trigrams, after string, limit int) ([]SearchDocument, error) {
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("invalid search batch size")
	}
	query := `SELECT path,body,revision FROM search_documents WHERE root_key=? AND path>?`
	args := []any{key, after}
	if words != "" {
		query += ` AND id IN (SELECT rowid FROM search_words WHERE search_words MATCH ?)`
		args = append(args, words)
	}
	if trigrams != "" {
		query += ` AND id IN (SELECT rowid FROM search_trigrams WHERE search_trigrams MATCH ?)`
		args = append(args, trigrams)
	}
	query += ` ORDER BY path LIMIT ?`
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]SearchDocument, 0, limit)
	for rows.Next() {
		var v SearchDocument
		if err = rows.Scan(&v.Path, &v.Body, &v.Revision); err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func (r *SearchRepository) HasChildren(ctx context.Context, key, prefix string) (bool, error) {
	var found bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM search_documents WHERE root_key=? AND path>=? AND path<?)`, key, prefix+"/", prefix+"0").Scan(&found)
	return found, err
}

// RemoveRoots drops derived data only; foreign keys are not relied upon for FTS.
func (r *SearchRepository) RemoveRoots(ctx context.Context, allowedPaths []string) error {
	rows, err := r.db.QueryContext(ctx, `SELECT root_key,path FROM search_roots`)
	if err != nil {
		return err
	}
	type root struct{ key, path string }
	var roots []root
	for rows.Next() {
		var v root
		if err = rows.Scan(&v.key, &v.path); err != nil {
			rows.Close()
			return err
		}
		roots = append(roots, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, v := range roots {
		keep := false
		for _, p := range allowedPaths {
			if p == v.path {
				keep = true
				break
			}
		}
		if keep {
			continue
		}
		for {
			docs, err := r.Candidates(ctx, v.key, "", "", "", 16)
			if err != nil {
				return err
			}
			if len(docs) == 0 {
				break
			}
			for _, d := range docs {
				if err = r.Delete(ctx, v.key, d.Path); err != nil {
					return err
				}
			}
		}
		if _, err = r.db.ExecContext(ctx, `DELETE FROM search_roots WHERE root_key=?`, v.key); err != nil {
			return err
		}
	}
	return nil
}
