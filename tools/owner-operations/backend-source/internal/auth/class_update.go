package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// UpdateClassTitle changes presentation only. The unique class code is immutable.
func (s *Store) UpdateClassTitle(ctx context.Context, actorID, classID, title string) (Class, error) {
	actorID, classID, title = teks(actorID), teks(classID), teks(title)
	if actorID == "" || classID == "" || !validJudulKelas(title) {
		return Class{}, ErrInvalidInput
	}
	err := s.immediateTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if err := requireActiveAdminTx(ctx, conn, actorID); err != nil {
			return err
		}
		var before string
		if err := conn.QueryRowContext(ctx, `SELECT title FROM classes WHERE id=? AND deleted_at IS NULL`, classID).Scan(&before); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if before == title {
			return nil
		}
		if _, err := conn.ExecContext(ctx, `UPDATE classes SET title=? WHERE id=? AND deleted_at IS NULL`, title, classID); err != nil {
			return fmt.Errorf("auth: update class title: %w", err)
		}
		return s.auditTx(ctx, conn, actorID, "class.updated", "class", classID, "Judul kelas diperbarui oleh admin", map[string]string{"count": "1"})
	})
	if err != nil {
		return Class{}, err
	}
	return s.ClassByID(ctx, classID)
}
