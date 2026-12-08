package db_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/db/dbtest"
)

func TestSeedOnlyOnFirstRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q.db")

	d, err := db.Open(t.Context(), path, dbtest.Seed)
	require.NoError(t, err)

	edited := dbsqlc.UpdateSettingsParams{
		Weekday: 3, StartTime: "19:30", FeeCents: 400, VenueName: "De Waag", VenueAddress: "Aalmarkt 21, Leiden", DefaultRoom: "downstairs",
	}
	require.NoError(t, d.UpdateSettings(t.Context(), edited))
	require.NoError(t, d.Close())

	d, err = db.Open(t.Context(), path, dbtest.Seed)
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })

	st, err := d.GetSettings(t.Context())
	require.NoError(t, err)
	require.Equal(t, "De Waag", st.VenueName, "a restart keeps the admin's settings")
}

// Litestream runs as another user in the owner's group and writes to the
// database files; -wal and -shm copy the main file's mode.
func TestDatabaseFilesAreGroupWritable(t *testing.T) {
	old := syscall.Umask(0o007)
	defer syscall.Umask(old)

	path := filepath.Join(t.TempDir(), "q.db")
	d, err := db.Open(t.Context(), path, dbtest.Seed)
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })

	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(path + suffix)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o660), info.Mode().Perm(), "q.db%s", suffix)
	}
}
