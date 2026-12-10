package cmd

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Bnei-Baruch/archive-stt/audiomatch"
	"github.com/Bnei-Baruch/archive-stt/drawings"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
)

var drawingsFlags struct {
	found, notFound     string
	python, script      string
	args, work          string
	keep, again, dryRun bool
	limit               int
	server              serverFlags
}

var drawingsCmd = &cobra.Command{
	Use:   "drawings <units file | ->",
	Short: "Find the drawings attached to lessons (MDB's image files) on their video and write them as annotations",
	Long: `Find the drawings attached to lessons (MDB's image files: a zip of the pictures, or a picture) on the
lessons' video, and write each board (the stages of one drawing) to the lesson as an automatic annotation
(PUT /cus/{lesson}/annotations/auto: kind drawing, origin mdb:<image file>/<the board's first picture>[#2 ...];
data: method video, video_file_uid, images, image, stages, shows, inliers, missing). Runs on the GPU host: the
pictures are found by drawings/find.py (--python with torch, lightglue, opencv; TASK-video-drawings.md).

    psql "$MDB_URL" -At -F $'\t' -f scripts/drawings-units.sql > drawings-units.txt    # once
    archive-stt drawings --dry-run --limit 20 drawings-units.txt
    archive-stt drawings --no-ssh --url http://127.0.0.1:8770 drawings-units.txt
    grep -e kMZd5v1v drawings-units.txt | archive-stt drawings -

The units: unit, type, film date, video file, its name, images (file:name, comma separated) by TABs, newest
first; the _orig_ images are not looked at. The video and the pictures are fetched into --work/<unit> (removed
after it, unless --keep). The annotation's time is the video's, on the file of the unit's markup (else as markup
would take it); if their lengths differ by over 2 s, the time is carried over by the sound (the video's found in
the file's, audiomatch.Shared: a title, parts cut out, a drift; data.video_time), and when under 80% of it is
found, nothing is written (failed: scale). An annotation is
accepted if every stage of its board is seen and it matched well (inliers >= 50), else suggested with
needs_review.

Lists: --found (unit, video, annotations, boards, pictures seen/all, statuses, results, time, the pictures not
seen) and --not-found (unit, video, reason); a unit in them is not done again, but one failed by an error --
unless --again. The server: as for markup (an SSH tunnel by --ssh / markup.ssh, or --no-ssh --url). Ctrl+C: the
unit is finished, no next one; a second one leaves at once.`,
	Args: cobra.ExactArgs(1),
	Run:  drawingsFn,
}

func init() {
	RootCmd.AddCommand(drawingsCmd)
	f := drawingsCmd.Flags()
	f.StringVar(&drawingsFlags.python, "python", "python3", "the python to run find.py with")
	f.StringVar(&drawingsFlags.script, "script", "drawings/find.py", "find.py")
	f.StringVar(&drawingsFlags.args, "args", "", "more arguments to find.py (e.g. \"--step 10 --thr 25\")")
	f.StringVar(&drawingsFlags.work, "work", "drawings-work", "where a unit's video and pictures are fetched to")
	f.BoolVar(&drawingsFlags.keep, "keep", false, "leave the video and pictures in --work")
	f.IntVar(&drawingsFlags.limit, "limit", 0, "at most this many units (0: all)")
	f.BoolVar(&drawingsFlags.again, "again", false, "do again the units in the lists")
	f.BoolVar(&drawingsFlags.dryRun, "dry-run", false, "only show what would be looked at")
	f.StringVar(&drawingsFlags.found, "found", "drawings-found.txt", "the units with drawings written: appended")
	f.StringVar(&drawingsFlags.notFound, "not-found", "drawings-failed.txt", "the units with none and why")
	drawingsFlags.server.add(f, 8775)
}

func drawingsFn(cmd *cobra.Command, args []string) {
	fl := drawingsFlags
	units, err := drawings.ReadUnits(args[0], os.Stdin)
	if err != nil {
		fatal("%v", err)
	}
	r := &drawings.Runner{Kmedia: kmedia.New(viper.GetString("kmedia.url"), viper.GetString("kmedia.cdn-url"),
		viper.GetDuration("kmedia.timeout")),
		Python: fl.python, Script: fl.script, Args: strings.Fields(fl.args), Work: fl.work, Keep: fl.keep,
		Again: fl.again, DryRun: fl.dryRun, Decode: audiomatch.Decode, FoundPath: fl.found, NotFoundPath: fl.notFound, Out: os.Stdout}
	todo, err := r.Prepare(units)
	if err != nil {
		fatal("%v", err)
	}
	if fl.limit > 0 && len(todo) > fl.limit {
		todo = todo[:fl.limit]
	}
	fmt.Printf("%s %d units: %d in the lists, %d to do\n", time.Now().Format("15:04:05"), len(units), r.Skipped,
		len(todo))
	if len(todo) == 0 {
		fmt.Println("nothing to do")
		return
	}
	if !fl.dryRun {
		if _, err := os.Stat(fl.script); err != nil {
			fatal("find.py: %v", err)
		}
	}
	ss := startSession(&fl.server, fl.dryRun, "this unit is finished")
	r.Base, r.HTTP, r.Stop = ss.Base, ss.HTTP, ss.Stop
	runErr := r.Run(ss.Ctx, todo)
	r.Summary()
	if runErr != nil {
		fmt.Fprintln(os.Stderr, runErr)
		ss.Exit(2)
	}
	ss.Exit(0)
}
