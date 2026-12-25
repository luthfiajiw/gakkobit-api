package user

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// AdminRepository isolates administrative user queries from HTTP handlers.
type AdminRepository interface {
	ListUsers(ctx context.Context, p utils.PaginationParams, roleFilter string) ([]Summary, int, error)
	ChangeUserRole(ctx context.Context, userID uuid.UUID, role Role) (Summary, error)
}

type dbAdminRepository struct {
	q db.Querier
}

func NewAdminRepository(q db.Querier) AdminRepository {
	return &dbAdminRepository{q: q}
}

func (r *dbAdminRepository) ListUsers(ctx context.Context, p utils.PaginationParams, roleFilter string) ([]Summary, int, error) {
	var whereClauses []string
	var args []any
	argIndex := 1

	if p.Search != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("(strpos(lower(display_name || ' ' || email), lower($%d)) > 0)", argIndex))
		args = append(args, p.Search)
		argIndex++
	}
	if roleFilter != "" && (roleFilter == string(RoleUser) || roleFilter == string(RoleAdmin)) {
		whereClauses = append(whereClauses, fmt.Sprintf("role = $%d", argIndex))
		args = append(args, roleFilter)
		argIndex++
	}

	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = " WHERE " + strings.Join(whereClauses, " AND ")
	}

	queryArgs := append([]any(nil), args...)
	query := "SELECT id, email, display_name, role, count(*) OVER() FROM users" + whereSQL + " ORDER BY created_at, id"
	if p.Paginated {
		query += fmt.Sprintf(" LIMIT $%d OFFSET $%d", argIndex, argIndex+1)
		queryArgs = append(queryArgs, p.Limit, p.Offset())
	}

	rows, err := r.q.Query(ctx, query, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	users := make([]Summary, 0)
	var total int
	for rows.Next() {
		var item Summary
		if err := rows.Scan(&item.ID, &item.Email, &item.DisplayName, &item.Role, &total); err != nil {
			return nil, 0, err
		}
		users = append(users, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(users) == 0 && p.Paginated && p.Offset() > 0 {
		countQuery := "SELECT count(*) FROM users" + whereSQL
		if err := r.q.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	return users, total, nil
}

func (r *dbAdminRepository) ChangeUserRole(ctx context.Context, userID uuid.UUID, role Role) (Summary, error) {
	var u Summary
	err := r.q.QueryRow(
		ctx,
		`UPDATE users SET role = $1, updated_at = NOW() WHERE id = $2 RETURNING id, email, display_name, role`,
		role,
		userID,
	).Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return Summary{}, utils.ErrUserNotFound
	}
	return u, err
}
