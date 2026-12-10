package cmd

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Bnei-Baruch/archive-stt/aitrns"
	"github.com/Bnei-Baruch/archive-stt/api"
	"github.com/Bnei-Baruch/archive-stt/audiomatch"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/mdb"
	"github.com/Bnei-Baruch/archive-stt/models"
	"github.com/Bnei-Baruch/archive-stt/pipeline"
	"github.com/Bnei-Baruch/archive-stt/recorded"
	"github.com/Bnei-Baruch/archive-stt/store"
	"github.com/Bnei-Baruch/archive-stt/utils"
	"github.com/Bnei-Baruch/archive-stt/version"
)

var serverCmd = &cobra.Command{
	Use:   "server",
	Short: "The API server and the loop that moves pending runs on",
	Run:   serverFn,
}

func init() {
	RootCmd.AddCommand(serverCmd)
}

// NewPipeline is the pipeline on the configured store and services
func NewPipeline() (*pipeline.Pipeline, error) {
	s, err := store.Open(viper.GetString("data.dir"))
	if err != nil {
		return nil, err
	}
	km := kmedia.New(viper.GetString("kmedia.url"), viper.GetString("kmedia.cdn-url"), viper.GetDuration("kmedia.timeout"))
	ai := aitrns.New(viper.GetString("ai-trns.url"), viper.GetString("ai-trns.key"), viper.GetDuration("ai-trns.timeout"))
	p := &pipeline.Pipeline{
		Store:        s,
		AiTrns:       ai,
		Kmedia:       km,
		RavClipsFrom: viper.GetString("ravclips.from"),
	}
	// a lesson that plays an earlier one: matched by sound (ffmpeg decodes it), its hosts named by ai-trns
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		p.Recorded = func(ctx context.Context, uid, language, audioURL, date string) (*models.Recorded, error) {
			return recorded.Find(ctx, km, audiomatch.Decode, uid, language, audioURL, date)
		}
		// a lesson the Rav is not in live: his clips' sources by their words, then by sound; his regions and
		// clips go to ai-trns (the hosts)
		if f := newRavClips(ai, km); f != nil {
			p.RavClips = f.Find
		} else {
			slog.Warn("no ravclips.elastic-url nor ravclips.qdrant-collection: the Rav's clips are not looked for")
		}
	} else {
		slog.Warn("no ffmpeg: lessons marked recorded are not matched with the earlier lesson, the Rav's clips " +
			"are not looked for (no hosts)")
	}
	if u := viper.GetString("mdb.url"); u != "" {
		m, err := mdb.Open(u)
		if err != nil {
			s.Close()
			return nil, err
		}
		p.Subtitles = m
	} else {
		slog.Warn("no mdb.url: the words always come from the STT, checked subtitles are not looked for")
	}
	return p, nil
}

func serverFn(cmd *cobra.Command, args []string) {
	slog.Info("starting archive-stt", "version", version.Version)
	p, err := NewPipeline()
	utils.Must(err)
	defer p.Store.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// the maintenance loop: pending runs move on even when nobody asks about them
	go func() {
		t := time.NewTicker(viper.GetDuration("server.tick"))
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				p.SyncAll()
			}
		}
	}()

	srv := &http.Server{
		Addr:              viper.GetString("server.bind-address"),
		Handler:           api.Handler(&api.Handlers{Pipeline: p, APIKeys: apiKeys(viper.GetString("server.api-keys"))}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		slog.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown", "err", err)
	}
}
