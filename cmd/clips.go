package cmd

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Bnei-Baruch/archive-stt/audiomatch"
	"github.com/Bnei-Baruch/archive-stt/batch"
	"github.com/Bnei-Baruch/archive-stt/clips"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/mdb"
)

var clipsFlags struct {
	types, ssh, url, found, notFound string
	single, again, dryRun, noSSH     bool
	parallel, port, limit            int
}

var clipsCmd = &cobra.Command{
	Use:   "clips [uid | file | -] ...",
	Short: "Find MDB's Hebrew clips in the lessons they were cut from, by their sound, and write them as annotations",
	Long: `Find MDB's clips in the lessons they were cut from, by their sound (audiomatch), and write each found one to
the lesson as an automatic annotation (PUT /cus/{lesson}/annotations/auto: kind clip, origin mdb:<clip uid>).

    archive-stt clips --single                       # the clips with one LESSON_PART source
    archive-stt clips --types VIDEO_PROGRAM_CHAPTER  # those cut from chapters of programs
    archive-stt clips --dry-run --limit 20           # which files would be compared; nothing decoded or written
    archive-stt clips hxIIatsc clips.txt             # only these clips (a uid per line, as markup takes them)

The pairs clip -> source come from MDB (mdb.url, read only): public clips with an original Hebrew file, public
sources of --types (comma separated; "" -- all). A lesson's sound is decoded once for all its clips; --parallel
clips of a lesson are matched at once. The files are those of the units' markup, else as markup would take them.
Found and sure -- accepted (public); else suggested with needs_review (coverage < 0.8, not in order, a gap over a
minute, no piece refined on the waveform, or, both marked up, under half of the clip's words the lesson's).

Lists: --found (clip, lesson, start-end, score, coverage, pieces, status, result, why to review) and --not-found
(clip, lesson, reason); a pair in them is not done again, but one not found by an error -- unless --again.
The server: as for markup (an SSH tunnel by --ssh / markup.ssh, or --no-ssh --url). Ctrl+C: the lesson's clips
are finished, no next lesson; a second one leaves at once.`,
	Run: clipsFn,
}

func init() {
	RootCmd.AddCommand(clipsCmd)
	f := clipsCmd.Flags()
	f.StringVar(&clipsFlags.types, "types", "LESSON_PART", "the sources' types, comma separated (\"\": all)")
	f.BoolVar(&clipsFlags.single, "single", false, "only the clips with one source")
	f.IntVar(&clipsFlags.limit, "limit", 0, "at most this many pairs (whole lessons; 0: all)")
	f.IntVar(&clipsFlags.parallel, "parallel", 2, "clips of a lesson matched at once")
	f.BoolVar(&clipsFlags.again, "again", false, "do again the pairs in the lists")
	f.BoolVar(&clipsFlags.dryRun, "dry-run", false, "only show which files would be compared")
	f.StringVar(&clipsFlags.found, "found", "clips-found.txt", "the clips found: appended")
	f.StringVar(&clipsFlags.notFound, "not-found", "clips-not-found.txt", "the clips not found and why")
	f.StringVar(&clipsFlags.ssh, "ssh", "", "the server for the tunnel, user@host (default: markup.ssh)")
	f.IntVar(&clipsFlags.port, "port", 8772, "the local end of the tunnel")
	f.BoolVar(&clipsFlags.noSSH, "no-ssh", false, "no tunnel: call --url directly")
	f.StringVar(&clipsFlags.url, "url", "", "the service (default: the tunnel, http://127.0.0.1:PORT)")
}

func clipsFn(cmd *cobra.Command, args []string) {
	fl := clipsFlags
	mdbURL := viper.GetString("mdb.url")
	if mdbURL == "" {
		fatal("mdb.url (ARCHIVE_STT_MDB_URL): the clips and their sources are read from MDB")
	}
	var only map[string]bool
	if len(args) > 0 {
		uids, err := batch.ReadUIDs(args, os.Stdin)
		if err != nil {
			fatal("%v", err)
		}
		only = map[string]bool{}
		for _, u := range uids {
			only[u] = true
		}
	}
	var types []string
	for _, t := range strings.Split(fl.types, ",") {
		if t = strings.TrimSpace(t); t != "" {
			types = append(types, t)
		}
	}

	db, err := mdb.Open(mdbURL)
	if err != nil {
		fatal("mdb: %v", err)
	}
	all, err := db.ClipSources(types, fl.single)
	db.Close()
	if err != nil {
		fatal("mdb: %v", err)
	}
	pairs := all[:0:0]
	given := map[string]bool{}
	for _, p := range all {
		if only == nil || only[p.Clip] {
			pairs = append(pairs, p)
			given[p.Clip] = true
		}
	}
	if only != nil && len(given) < len(only) {
		var none []string
		for u := range only {
			if !given[u] {
				none = append(none, u)
			}
		}
		fmt.Printf("no source of these types in MDB: %s\n", strings.Join(none, " "))
	}

	client := &http.Client{Timeout: 60 * time.Second}
	base := strings.TrimRight(fl.url, "/")
	if base == "" {
		base = fmt.Sprintf("http://127.0.0.1:%d", fl.port)
	}
	r := &clips.Runner{Base: base, HTTP: client,
		Kmedia: kmedia.New(viper.GetString("kmedia.url"), viper.GetString("kmedia.cdn-url"),
			viper.GetDuration("kmedia.timeout")),
		Decode: audiomatch.Decode, Parallel: fl.parallel, Again: fl.again, DryRun: fl.dryRun,
		FoundPath: fl.found, NotFoundPath: fl.notFound, Out: os.Stdout}
	todo, err := r.Prepare(pairs)
	if err != nil {
		fatal("%v", err)
	}
	if fl.limit > 0 && len(todo) > fl.limit {
		n := fl.limit // whole lessons: to the end of the last one's clips
		for n < len(todo) && todo[n].Source == todo[n-1].Source {
			n++
		}
		todo = todo[:n]
	}
	lessons := map[string]bool{}
	for _, p := range todo {
		lessons[p.Source] = true
	}
	single := ""
	if fl.single {
		single = ", one source only"
	}
	fmt.Printf("%s %d pairs clip -> source (types %q%s): %d in the lists, %d to do in %d lessons\n",
		time.Now().Format("15:04:05"), len(pairs), fl.types, single, r.Skipped, len(todo), len(lessons))
	if len(todo) == 0 {
		fmt.Println("nothing to do")
		return
	}

	var tunnel *exec.Cmd
	switch {
	case fl.dryRun && !fl.noSSH:
		r.Base = publicURL // a dry run only reads: the public proxy will do
	case !fl.noSSH:
		server := fl.ssh
		if server == "" {
			server = viper.GetString("markup.ssh")
		}
		if server == "" {
			fatal("the server for the tunnel: --ssh user@host, markup.ssh in config.toml or ARCHIVE_STT_MARKUP_SSH " +
				"(or --no-ssh --url ...)")
		}
		tunnel = openTunnel(server, fl.port, base, client)
	}
	exit := func(code int) {
		if tunnel != nil {
			tunnel.Process.Kill()
		}
		os.Exit(code)
	}

	ctx, cancel := context.WithCancel(context.Background())
	stop := make(chan struct{})
	r.Stop = stop
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		fmt.Println("stopping: this lesson's clips are finished (Ctrl+C again: leave now)")
		close(stop)
		<-signals
		cancel()
		exit(130)
	}()

	runErr := r.Run(ctx, todo)
	r.Summary()
	if runErr != nil {
		fmt.Fprintln(os.Stderr, runErr)
		exit(2)
	}
	exit(0)
}
