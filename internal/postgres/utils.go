package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func userPasswordValid(ctx context.Context, conn *pgx.Conn, username, password string) (bool, error) {
	config := conn.Config().Copy()
	config.User = username
	config.Password = password
	config.Database = "postgres"

	testConn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return false, nil
	}
	defer testConn.Close(ctx)

	return true, nil
}
