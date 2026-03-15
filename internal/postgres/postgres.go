package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func Connection(host string, port int, username, password, database string) (*pgx.Conn, error) {
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", username, password, host, port, database)

	connectCtx, connectCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer connectCancel()

	conn, err := pgx.Connect(connectCtx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}

	pingCtx, pingCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer pingCancel()

	if err := conn.Ping(pingCtx); err != nil {
		conn.Close(pingCtx)
		return nil, fmt.Errorf("ping: %w", err)
	}

	return conn, nil
}

func CreateUser(ctx context.Context, conn *pgx.Conn, username, password string) error {
	var exists bool
	err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname = $1)", username).Scan(&exists)
	if err != nil {
		return fmt.Errorf("check user: %w", err)
	}

	passwordQuoted := strings.ReplaceAll(password, "'", "''")

	if exists {
		valid, err := userPasswordValid(ctx, conn, username, passwordQuoted)
		if err != nil {
			return fmt.Errorf("check password: %w", err)
		}
		if !valid {
			_, err = conn.Exec(ctx, fmt.Sprintf("ALTER USER %s WITH PASSWORD '%s'",
				pgx.Identifier{username}.Sanitize(),
				passwordQuoted,
			))
			if err != nil {
				return fmt.Errorf("update password: %w", err)
			}
		}
		return nil
	}

	_, err = conn.Exec(ctx, fmt.Sprintf("CREATE USER %s WITH PASSWORD '%s'",
		pgx.Identifier{username}.Sanitize(),
		passwordQuoted,
	))
	if err != nil {
		return fmt.Errorf("create user: %w", err)
	}

	return nil
}

func DropUser(ctx context.Context, conn *pgx.Conn, username, databaseName string) error {
	sanitizedUser := pgx.Identifier{username}.Sanitize()

	config := conn.Config().Copy()
	config.Database = databaseName

	targetConn, err := Connection(config.Host, int(config.Port), config.User, config.Password, databaseName)
	if err != nil {
		return fmt.Errorf("connect to target database: %w", err)
	}
	defer targetConn.Close(ctx)

	// 1. Reassign owned by the user
	_, err = targetConn.Exec(ctx, fmt.Sprintf("REASSIGN OWNED BY %s TO postgres", sanitizedUser))
	if err != nil {
		return fmt.Errorf("reassign owned by: %w", err)
	}

	// 2. Drop remaining privileges
	_, err = targetConn.Exec(ctx, fmt.Sprintf("DROP OWNED BY %s", sanitizedUser))
	if err != nil {
		return fmt.Errorf("drop owned by: %w", err)
	}

	// 3. Drop user
	_, err = conn.Exec(ctx, fmt.Sprintf("DROP USER %s", sanitizedUser))
	if err != nil {
		return fmt.Errorf("drop user: %w", err)
	}

	return nil
}

func CreateDatabase(ctx context.Context, conn *pgx.Conn, databaseName string) error {
	var exists bool
	err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname = $1)", databaseName).Scan(&exists)
	if err != nil {
		return fmt.Errorf("check database: %w", err)
	}

	if exists {
		return nil
	}

	_, err = conn.Exec(ctx, fmt.Sprintf("CREATE DATABASE %s", pgx.Identifier{databaseName}.Sanitize()))
	if err != nil {
		return fmt.Errorf("create database: %w", err)
	}

	return nil
}

func DropDatabase(ctx context.Context, conn *pgx.Conn, databaseName string) error {
	_, err := conn.Exec(ctx, fmt.Sprintf("DROP DATABASE %s", pgx.Identifier{databaseName}.Sanitize()))
	if err != nil {
		return fmt.Errorf("drop database: %w", err)
	}
	return nil
}

func GrantPermissions(ctx context.Context, conn *pgx.Conn, username string) error {
	sanitizedUser := pgx.Identifier{username}.Sanitize()

	queries := []string{
		fmt.Sprintf("ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO %s", sanitizedUser),
		fmt.Sprintf("ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE ON SEQUENCES TO %s", sanitizedUser),
	}

	for _, q := range queries {
		if _, err := conn.Exec(ctx, q); err != nil {
			return fmt.Errorf("grant permissions: %w", err)
		}
	}

	return nil
}
