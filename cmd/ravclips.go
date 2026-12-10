package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Bnei-Baruch/archive-stt/aitrns"
	"github.com/Bnei-Baruch/archive-stt/audiomatch"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/models"
	"github.com/Bnei-Baruch/archive-stt/ravclips"
)

// newRavClips is the finder of the Rav's clips on the configured services; nil if neither search is configured
func newRavClips(ai *aitrns.Client, km *kmedia.Client) *ravclips.Finder {
	f := &ravclips.Finder{Kmedia: km, Decode: audiomatch.Decode}
	if u := viper.GetString("ravclips.elastic-url"); u != "" {
		f.Elastic = &ravclips.Elastic{URL: u, Index: viper.GetString("ravclips.elastic-index"),
			HTTP: &http.Client{Timeout: 30 * time.Second}, Pause: 100 * time.Millisecond}
	}
	if c := viper.GetString("ravclips.qdrant-collection"); c != "" && ai != nil {
		f.Vectors = &ravclips.Vectors{AiTrns: ai, Model: viper.GetString("ravclips.embedding-model"), Collection: c}
	}
	if f.Elastic == nil && f.Vectors == nil {
		return nil
	}
	return f
}

var ravclipsAPI string

var ravclipsCmd = &cobra.Command{
	Use:   "ravclips <unit uid>",
	Short: "The Rav's recorded clips in a lesson (JSON), from its current markup: for a look at one",
	Long: `Where the Rav speaks in the lesson (its current markup on the archive-stt server, --api) and which earlier
lessons those are clips of (package ravclips): by the words in the search index (ravclips.elastic-url) and in
Qdrant (through ai-trns), then by sound.

    archive-stt ravclips aCCpgNKK --api http://127.0.0.1:8770`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		uid := args[0]
		km := kmedia.New(viper.GetString("kmedia.url"), viper.GetString("kmedia.cdn-url"), viper.GetDuration("kmedia.timeout"))
		ai := aitrns.New(viper.GetString("ai-trns.url"), viper.GetString("ai-trns.key"), viper.GetDuration("ai-trns.timeout"))
		f := newRavClips(ai, km)
		if f == nil {
			fatal("no search: ravclips.elastic-url and ravclips.qdrant-collection are empty")
		}
		var doc struct {
			Media struct {
				FileUID string `json:"file_uid"`
			} `json:"media"`
			Paragraphs []struct {
				Speaker string  `json:"speaker"`
				Start   float64 `json:"start"`
				End     float64 `json:"end"`
			} `json:"paragraphs"`
		}
		if err := getJSON(ravclipsAPI+"/cus/"+url.PathEscape(uid)+"/markup", &doc); err != nil {
			fatal("markup: %v", err)
		}
		var ps []models.DiarizeParagraph
		end := 0.0
		for _, p := range doc.Paragraphs {
			ps = append(ps, models.DiarizeParagraph{Speaker: p.Speaker, Start: p.Start, End: p.End})
			end = max(end, p.End)
		}
		var words []models.Word
		for t := 0.0; t < end; t += 890 {
			var page struct {
				Words []struct {
					T string  `json:"t"`
					S float64 `json:"s"`
					E float64 `json:"e"`
				} `json:"words"`
			}
			q := fmt.Sprintf("%s/cus/%s/text?from=%g&to=%g", ravclipsAPI, url.PathEscape(uid), t, min(end, t+890))
			if err := getJSON(q, &page); err != nil {
				fatal("text: %v", err)
			}
			for _, w := range page.Words {
				if n := len(words); n == 0 || w.S > words[n-1].Start {
					words = append(words, models.Word{Word: w.T, Start: w.S, End: w.E})
				}
			}
		}
		unit, err := km.FetchUnit(uid)
		if err != nil {
			fatal("%v", err)
		}
		file := kmedia.MediaFile(unit, ravclips.Language)
		if file == nil {
			fatal("%s: no Hebrew sound", uid)
		}
		t0 := time.Now()
		r, err := f.Find(context.Background(), uid, unit.FilmDate, km.AudioURL(file.ID), ps, words)
		if err != nil {
			fatal("%v", err)
		}
		fmt.Fprintf(os.Stderr, "%s: %d regions, %d clips; %s\n", uid, len(r.Regions), len(r.Clips), time.Since(t0).Round(time.Second))
		if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
			fatal("%v", err)
		}
	},
}

func getJSON(u string, out interface{}) error {
	res, err := http.Get(u)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %d", u, res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func init() {
	ravclipsCmd.Flags().StringVar(&ravclipsAPI, "api", "http://127.0.0.1:8770", "the archive-stt server")
	RootCmd.AddCommand(ravclipsCmd)
}
