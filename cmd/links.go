package cmd

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/links"
)

var linksFlags struct {
	found, notFound string
	extract         bool
	again, dryRun   bool
	limit           int
	server          serverFlags
}

var linksCmd = &cobra.Command{
	Use:   "links <result.json | a list>",
	Short: "Write the clips given by links to a unit with its time (kabbalahmedia.info/.../cu/<uid>?sstart=..&send=..) as annotations",
	Long: `Write the clips given by links to a kmedia unit with its time
(https://kabbalahmedia.info/lessons/cu/<uid>?sstart=2m26s&send=4m31s) to that unit as automatic annotations
(PUT /cus/{uid}/annotations/auto: kind clip, origin link:<uid>/<start>-<end>, data: method link, url, sources),
accepted at once: a person chose the place. The time is on the file of the unit's markup, or the one markup would
take if there is none yet (its audio and video are in sync).

    archive-stt links --extract ChatExport_2026-12-02/result.json > links.txt    # the links, to choose from
    archive-stt links --dry-run links.txt     # what would be written
    archive-stt links links.txt

The input: a Telegram export (Telegram Desktop: Export chat history, JSON; *.json) or a list -- as --extract writes
it (uid, start, end -- seconds, the link, the message's date, chat/message, the text before the link; a line
deleted or commented out with # is not taken; start and end may be changed by hand), or a link per line. The same
place linked again is one annotation with all its sources. Times written loosely are read: "44m42" -- 44m42s,
"1h47" -- 1h47m, "46m6sI" -- 46m6s (data.url_fixed). A link with no end (send) -- to the file's end. Not written
(--not-found): an end not after its start, past the file's end (by more than 5 s; less -- cut to it), a unit kmedia does not have or with
no sound.

Lists: --found (uid, start-end, file, start-end written, markup or not, sources, result) and --not-found (uid,
start-end, reason); a link in them is not done again, but one not written by an error -- unless --again. The
server: as for markup (an SSH tunnel by --ssh / markup.ssh, or --no-ssh --url). Ctrl+C: the unit's links are
finished, no next unit; a second one leaves at once.`,
	Args: cobra.ExactArgs(1),
	Run:  linksFn,
}

func init() {
	RootCmd.AddCommand(linksCmd)
	f := linksCmd.Flags()
	f.BoolVar(&linksFlags.extract, "extract", false, "write the links as a list to stdout, to choose from; nothing else")
	f.BoolVar(&linksFlags.again, "again", false, "do again the links in the lists")
	f.BoolVar(&linksFlags.dryRun, "dry-run", false, "check, but write nothing")
	f.IntVar(&linksFlags.limit, "limit", 0, "only so many links (whole units), 0 -- all")
	f.StringVar(&linksFlags.found, "found", "links-found.txt", "the links written: appended")
	f.StringVar(&linksFlags.notFound, "not-found", "links-not-found.txt", "the links not written and why")
	linksFlags.server.add(f, 8774)
}

func linksFn(cmd *cobra.Command, args []string) {
	fl := linksFlags
	read := links.ReadList
	if strings.HasSuffix(strings.ToLower(args[0]), ".json") {
		read = links.ReadTelegram
	}
	all, bad, err := read(args[0])
	if err != nil {
		fatal("%v", err)
	}
	if fl.extract {
		if err := links.Extract(os.Stdout, all, bad); err != nil {
			fatal("%v", err)
		}
		return
	}
	for _, b := range bad {
		fmt.Fprintf(os.Stderr, "skipped: %s: %s\n", b.URL, b.Reason)
	}

	r := &links.Runner{Kmedia: kmedia.New(viper.GetString("kmedia.url"), viper.GetString("kmedia.cdn-url"),
		viper.GetDuration("kmedia.timeout")),
		Again: fl.again, DryRun: fl.dryRun, FoundPath: fl.found, NotFoundPath: fl.notFound, Out: os.Stdout}
	todo, err := r.Prepare(all)
	if err != nil {
		fatal("%v", err)
	}
	if fl.limit > 0 && len(todo) > fl.limit {
		n := fl.limit // whole units
		for n < len(todo) && todo[n].UID == todo[n-1].UID {
			n++
		}
		todo = todo[:n]
	}
	units := map[string]bool{}
	for _, l := range todo {
		units[l.UID] = true
	}
	fmt.Printf("%s %d links (%d unreadable): %d in the lists, %d to do in %d units\n", time.Now().Format("15:04:05"),
		len(all), len(bad), r.Skipped, len(todo), len(units))
	if len(todo) == 0 {
		fmt.Println("nothing to do")
		return
	}
	ss := startSession(&fl.server, fl.dryRun, "this unit's links are finished")
	r.Base, r.HTTP, r.Stop = ss.Base, ss.HTTP, ss.Stop
	runErr := r.Run(ss.Ctx, todo)
	r.Summary()
	if runErr != nil {
		fmt.Fprintln(os.Stderr, runErr)
		ss.Exit(2)
	}
	ss.Exit(0)
}
