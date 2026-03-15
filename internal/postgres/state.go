package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	dbv1alpha1 "github.com/juli3nk/postgres-provisioner/api/v1alpha1"
)

type State struct {
	UserExists         bool
	UserHasLogin       bool
	PasswordValid      bool
	DatabaseExists     bool
	PermissionsGranted bool
}

// GetCurrentState queries the actual state of the user, database, and permissions.
// It connects to the target database (reusing the admin connection config) only when
// both the user and the database already exist, to avoid unnecessary connection attempts.
func GetCurrentState(ctx context.Context, adminConn *pgx.Conn, databaseName, username, password string) (*State, error) {
	var state State

	err := adminConn.QueryRow(ctx, `
		SELECT
			EXISTS(SELECT 1 FROM pg_roles WHERE rolname = $1),
			COALESCE((SELECT rolcanlogin FROM pg_roles WHERE rolname = $1), false)
	`, username).Scan(&state.UserExists, &state.UserHasLogin)
	if err != nil {
		return nil, fmt.Errorf("check user: %w", err)
	}

	if state.UserExists {
		valid, err := userPasswordValid(ctx, adminConn, username, password)
		if err != nil {
			return nil, fmt.Errorf("check password: %w", err)
		}
		state.PasswordValid = valid
	}

	err = adminConn.QueryRow(
		ctx,
		`SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname = $1)`,
		databaseName,
	).Scan(&state.DatabaseExists)
	if err != nil {
		return nil, fmt.Errorf("check database: %w", err)
	}

	if state.UserExists && state.DatabaseExists {
		cfg := adminConn.Config().Copy()
		cfg.Database = databaseName

		dbConn, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("connect to target database: %w", err)
		}
		defer dbConn.Close(ctx)

		// Check whether default table privileges have been granted to the user in the
		// public schema. This mirrors the ALTER DEFAULT PRIVILEGES applied by GrantPermissions.
		err = dbConn.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM pg_default_acl da
				JOIN pg_namespace n ON n.oid = da.defaclnamespace
				WHERE n.nspname = 'public'
				  AND da.defaclobjtype = 'r'
				  AND EXISTS (
				      SELECT 1 FROM unnest(da.defaclacl) AS acl
				      WHERE acl::text LIKE $1 || '=%'
				  )
			)
		`, username).Scan(&state.PermissionsGranted)
		if err != nil {
			return nil, fmt.Errorf("check permissions: %w", err)
		}
	}

	return &state, nil
}

func HasDrift(spec dbv1alpha1.PostgresDatabaseSpec, current *State) bool {
	if !current.UserExists {
		return true
	}
	if !current.PasswordValid {
		return true
	}
	if !current.DatabaseExists {
		return true
	}
	if !current.PermissionsGranted {
		return true
	}
	return false
}
