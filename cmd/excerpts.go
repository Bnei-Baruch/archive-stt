package cmd

import (
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/Bnei-Baruch/archive-stt/excerpts"
)

var excerptsFlags struct {
	lessons, from, to, found, notFound string
	again, dryRun                      bool
	server                             serverFlags
}

var excerptsCmd = &cobra.Command{
	Use:   "excerpts <the excerpts' folder of days>",
	Short: "Find the excerpts written down by day (peimot) in the lessons of their day, by their words, and write them as annotations",
	Long: `Find the excerpts of the Rav's words written down by day (peimot: "טעימות", "פעימות הלב"; edited, not word for
word) in the lessons of their day, by their words, and write each found one to its lesson as an automatic annotation
(PUT /cus/{lesson}/annotations/auto: kind clip, origin peimot:<dd.mm.yyyy>/<document>/<NNN>, its title and text
in the annotation's texts, he).

    psql "$MDB_URL" -At -F $'\t' -f scripts/peimot-lessons.sql > peimot-lessons.txt    # once
    archive-stt excerpts --from 2025-01-01 --to 2025-01-07 /Volumes/Data/mdb-search/peimot/txt
    archive-stt excerpts --dry-run --from 2025-01-01 --to 2025-01-01 <folder>    # what would be written

The folder: <dd.mm.yyyy>/<document>/NNN.txt (scripts/peimot/extract_peimot.py); a title line all in *...* is the part of
the lesson the excerpts after it are from. The lessons of a day: --lessons (scripts/peimot-lessons.sql); they must
be marked up (markup) -- a day with none of them marked up is an error, done again by the next pass. An excerpt is
looked for only in the lessons of its day, by pieces of its words (search.Anchored over the lesson's transcript,
else the heard words); found in several -- the lesson with the lowest number that day (the morning one). Of its
words in the place: 60% or more -- accepted; 40% to 60% -- suggested, needs_review; less -- not found. Shorter than
10 words -- not looked for.

Lists: --found (excerpt, day, lesson, its number, start-end, share, matched/words, status, result, the other
lessons it is in) and --not-found (excerpt, day, reason); an excerpt in them is not done again, but one not found
by an error -- unless --again. The server: as for markup (an SSH tunnel by --ssh / markup.ssh, or --no-ssh --url).
Ctrl+C: the day is finished, no next day; a second one leaves at once.`,
	Args: cobra.ExactArgs(1),
	Run:  excerptsFn,
}

func init() {
	RootCmd.AddCommand(excerptsCmd)
	f := excerptsCmd.Flags()
	f.StringVar(&excerptsFlags.lessons, "lessons", "peimot-lessons.txt", "the lessons by day (scripts/peimot-lessons.sql)")
	f.StringVar(&excerptsFlags.from, "from", "", "the first day, YYYY-MM-DD (none: from the first)")
	f.StringVar(&excerptsFlags.to, "to", "", "the last day, YYYY-MM-DD (none: to the last)")
	f.BoolVar(&excerptsFlags.again, "again", false, "do again the excerpts in the lists")
	f.BoolVar(&excerptsFlags.dryRun, "dry-run", false, "find, but write nothing")
	f.StringVar(&excerptsFlags.found, "found", "excerpts-found.txt", "the excerpts found: appended")
	f.StringVar(&excerptsFlags.notFound, "not-found", "excerpts-not-found.txt", "the excerpts not found and why")
	excerptsFlags.server.add(f, 8773)
}

func day(s, flag string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		fatal("--%s: YYYY-MM-DD", flag)
	}
	return t
}

func excerptsFn(cmd *cobra.Command, args []string) {
	fl := excerptsFlags
	lessons, err := excerpts.ReadLessons(fl.lessons)
	if err != nil {
		fatal("%v", err)
	}
	all, err := excerpts.ReadExcerpts(args[0], day(fl.from, "from"), day(fl.to, "to"))
	if err != nil {
		fatal("%v", err)
	}
	r := &excerpts.Runner{Lessons: lessons, Again: fl.again, DryRun: fl.dryRun, FoundPath: fl.found,
		NotFoundPath: fl.notFound, Out: os.Stdout}
	todo, err := r.Prepare(all)
	if err != nil {
		fatal("%v", err)
	}
	days := map[string]bool{}
	for _, e := range todo {
		days[e.Day] = true
	}
	fmt.Printf("%s %d excerpts: %d in the lists, %d to do in %d days\n", time.Now().Format("15:04:05"), len(all),
		r.Skipped, len(todo), len(days))
	if len(todo) == 0 {
		fmt.Println("nothing to do")
		return
	}
	ss := startSession(&fl.server, fl.dryRun, "this day is finished")
	r.Base, r.HTTP, r.Stop = ss.Base, ss.HTTP, ss.Stop
	runErr := r.Run(ss.Ctx, todo)
	r.Summary()
	if runErr != nil {
		fmt.Fprintln(os.Stderr, runErr)
		ss.Exit(2)
	}
	ss.Exit(0)
}
