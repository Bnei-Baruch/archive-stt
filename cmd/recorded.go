package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Bnei-Baruch/archive-stt/audiomatch"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/recorded"
)

var recordedCmd = &cobra.Command{
	Use:   "recorded <unit uid>",
	Short: "Where a lesson marked \"(מוקלט מתאריך …)\" plays the earlier lesson: its spans (JSON), for a look at one",
	Long: `A lesson that plays a recording of an earlier one (package recorded): the lesson parts of the date in its
name matched with it by sound; the source and the spans of the lesson it covers -- what a run sends to ai-trns
(recorded=), the voices outside them being the hosts.

    archive-stt recorded 69tFaC6L`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		uid := args[0]
		k := kmedia.New(viper.GetString("kmedia.url"), viper.GetString("kmedia.cdn-url"), viper.GetDuration("kmedia.timeout"))
		name, err := k.UnitName(uid, recorded.Language)
		if err != nil {
			fatal("%v", err)
		}
		date, ok := recorded.Date(name)
		if !ok {
			fatal("%s: no mark in its name: %s", uid, name)
		}
		unit, err := k.FetchUnit(uid)
		if err != nil {
			fatal("%v", err)
		}
		language := kmedia.OriginalLanguage(unit)
		audio, _ := kmedia.LessonFiles(unit, language)
		if audio == nil {
			fatal("%s: no %s audio", uid, language)
		}
		t0 := time.Now()
		r, err := recorded.Find(context.Background(), k, audiomatch.Decode, uid, language, k.AudioURL(audio.ID), date)
		if err != nil {
			fatal("%v", err)
		}
		fmt.Fprintf(os.Stderr, "%s: %s; %s\n", uid, name, time.Since(t0).Round(time.Second))
		if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
			fatal("%v", err)
		}
	},
}

func init() {
	RootCmd.AddCommand(recordedCmd)
}
