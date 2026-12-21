package cmd

import (
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Bnei-Baruch/archive-stt/store"
)

// backup: in the container, while the server runs (docker compose exec archive_stt /archive-stt backup ...)
var backupCmd = &cobra.Command{
	Use:   "backup <file>",
	Short: "Write a checked copy of the database (data.dir/archive-stt.db) to a file while the server runs",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		t0 := time.Now()
		size, err := store.Backup(viper.GetString("data.dir"), args[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, "backup:", err)
			os.Exit(1)
		}
		fmt.Printf("%s: %d bytes, %s\n", args[0], size, time.Since(t0).Round(time.Millisecond))
	},
}

func init() {
	RootCmd.AddCommand(backupCmd)
}
