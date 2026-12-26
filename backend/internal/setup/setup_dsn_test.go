package setup

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildPostgresDSNEscapesPassword(t *testing.T) {
	cfg := &DatabaseConfig{
		Host:     "127.0.0.1",
		Port:     5432,
		User:     "sub2api",
		Password: `p'a\s s sslmode=disable`,
		DBName:   "sub2api",
		SSLMode:  "require",
	}

	dsn := buildPostgresDSN(cfg, cfg.DBName)
	require.Equal(
		t,
		`host=127.0.0.1 port=5432 user=sub2api password='p\'a\\s s sslmode=disable' dbname=sub2api sslmode=require`,
		dsn,
	)

	emptyCfg := *cfg
	emptyCfg.Password = ""
	require.Contains(t, buildPostgresDSN(&emptyCfg, "sub2api"), "password=''")
}
