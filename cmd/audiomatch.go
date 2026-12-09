package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/Bnei-Baruch/archive-stt/audiomatch"
)

var audiomatchCmd = &cobra.Command{
	Use:   "audiomatch <clip file | URL> <lesson file | URL>",
	Short: "Where a clip's sound is in a lesson's: its pieces (JSON), for a look at one clip",
	Long: `Where a clip's sound is in the sound of the lesson it was cut from (package audiomatch): the clip's pieces in
the lesson, found, score, coverage -- as JSON on stdout, the seconds each step took on stderr.

    archive-stt audiomatch https://cdn.kabbalahmedia.info/<clip file> https://cdn.kabbalahmedia.info/<lesson file>

--shared: every piece of the second's sound in the first, wherever (audiomatch.Shared): a lesson that plays a
recording of an earlier lesson ("(מוקלט מתאריך …)") against that lesson.`,
	Args: cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		ctx := context.Background()
		t0 := time.Now()
		clip, err := audiomatch.Decode(ctx, args[0])
		if err != nil {
			fatal("%v", err)
		}
		t1 := time.Now()
		lesson, err := audiomatch.Decode(ctx, args[1])
		if err != nil {
			fatal("%v", err)
		}
		t2 := time.Now()
		locate := audiomatch.Locate
		if audiomatchShared {
			locate = audiomatch.Shared
		}
		m := locate(clip, lesson, nil)
		t3 := time.Now()
		fmt.Fprintf(os.Stderr, "clip %.1f s, lesson %.1f s; decoding %.1f + %.1f s, matching %.2f s\n",
			float64(len(clip))/audiomatch.SR, float64(len(lesson))/audiomatch.SR, t1.Sub(t0).Seconds(),
			t2.Sub(t1).Seconds(), t3.Sub(t2).Seconds())
		out := map[string]interface{}{"found": false, "match": m, "matching_s": t3.Sub(t2).Seconds()}
		if m != nil {
			out["found"] = m.Found()
		}
		enc := json.NewEncoder(os.Stdout)
		if err := enc.Encode(out); err != nil {
			fatal("%v", err)
		}
	},
}

var audiomatchShared bool

func init() {
	audiomatchCmd.Flags().BoolVar(&audiomatchShared, "shared", false, "every shared piece, wherever (audiomatch.Shared)")
	RootCmd.AddCommand(audiomatchCmd)
}
