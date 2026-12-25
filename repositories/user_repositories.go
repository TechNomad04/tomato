package repositories

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"tomato/models"
)

var ErrEmailTaken = errors.New("email already exists")

type UserRepository struct {
	DB *pgxpool.Pool
}

func (r *UserRepository) CreateUser(ctx context.Context, user *models.User) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	query := `
		INSERT INTO users (username, email, password_hash, role, city, lat, lng)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, created_at
	`
	err = tx.QueryRow(
		ctx,
		query,
		user.Username,
		user.Email,
		user.PasswordHash,
		user.Role,
		user.City,
		user.Lat,
		user.Lng,
	).Scan(&user.ID, &user.CreatedAt)

	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if pgErr.ConstraintName == "users_email_key" ||
				pgErr.ConstraintName == "users_email_unique" ||
				pgErr.ConstraintName == "users_email_lower_unique" {
				return ErrEmailTaken
			}
		}
		return err
	}

	if user.Role == "rider" {
		if _, err := tx.Exec(ctx, `
			INSERT INTO rider_profiles (user_id, capacity, city, last_lat, last_lng)
			VALUES ($1, 2, $2, $3, $4)
			ON CONFLICT (user_id) DO NOTHING
		`, user.ID, user.City, user.Lat, user.Lng); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

func (r *UserRepository) GetUserByEmail(ctx context.Context, email string) (*models.User, error) {
	query := `
		SELECT id, username, email, password_hash, role, city, lat, lng, created_at
		FROM users
		WHERE LOWER(email) = LOWER($1)
	`
	var user models.User
	err := r.DB.QueryRow(ctx, query, email).Scan(
		&user.ID,
		&user.Username,
		&user.Email,
		&user.PasswordHash,
		&user.Role,
		&user.City,
		&user.Lat,
		&user.Lng,
		&user.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (r *UserRepository) GetUserByID(ctx context.Context, id int64) (*models.User, error) {
	query := `
		SELECT id, username, email, password_hash, role, city, lat, lng, created_at
		FROM users
		WHERE id = $1
	`
	var user models.User
	err := r.DB.QueryRow(ctx, query, id).Scan(
		&user.ID,
		&user.Username,
		&user.Email,
		&user.PasswordHash,
		&user.Role,
		&user.City,
		&user.Lat,
		&user.Lng,
		&user.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (r *UserRepository) UpdateUserLocation(ctx context.Context, id int64, city string, lat, lng *float64) error {
	tag, err := r.DB.Exec(ctx, `
		UPDATE users
		SET city = $1, lat = COALESCE($2, lat), lng = COALESCE($3, lng)
		WHERE id = $4
	`, city, lat, lng, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
