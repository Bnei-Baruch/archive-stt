// Package api: the HTTP API (net/http).
//
//	POST /cus/{uid}/markup?language=&force=false   a first run -> 202 + the run   (X-API-Key if keys are set, else from this host only)
//	POST /cus/{uid}/rebuild?run=                   a new revision auto from a run's kept words and diarization
//	                                               and the transcript now, no ai-trns -> 201 (200 if unchanged)
//	POST /cus/{uid}/speakers?run=&batch=          the speakers again (new voice samples) on a run's kept words, no
//	                                               STT: a run of kind speakers -> 202 + the run
//	GET  /cus/{uid}/markup?rev=                    the markup document, public; 404 until a run is ready
//	GET  /cus/{uid}/timecode?lang=                 the time of every word of the transcript: paragraphs[p][w] --
//	                                               the w-th word (by whitespace) of the p-th <p> of its doc2html;
//	                                               public; 404 without markup on a transcript
//	GET  /cus?lang=                                the content units whose current revision has no transcript:
//	                                               [{uid, language}]; public
//	GET  /cus/{uid}/content?lang=                  the heard words as plain text, paragraphs apart by an empty
//	                                               line (for a search engine, where there is no transcript); public
//	GET  /cus/{uid}/locate?q=&lang=                fragments of the text (a search engine's highlights) -- the
//	                                               transcript's, else the heard words -- by their first and last
//	                                               words and length: q=<first>|<last>|<n>, the last two optional,
//	                                               up to 20; where (p, w: in the transcript only), when (start,
//	                                               end), the chapter; public
//	GET  /cus/{uid}/text?at= | ?from=&to=, &lang=  the words (the transcript's, else the heard ones), paragraphs
//	                                               and chapters at a moment or in a span (up to 15 min); public
//	GET  /cus/{uid}/find?q=&lang=&limit=10         where the phrase is said: [{start, end, score, context,
//	                                               paragraph, chapter}], the best first; public
//	GET  /cus/{uid}/segments?lang=&rev=&target_words=300&max_words=450&status=
//	                                               the lesson cut by meaning for a vector index: chapters,
//	                                               questions of one student and commentary on one reading packed
//	                                               up to target words, longer ones cut; with type, titles, the
//	                                               reading they follow, speakers, time, text, the annotations
//	                                               overlapping (status: as the annotations') and the earlier
//	                                               lessons played there; public
//	GET  /cus/{uid}/runs                           the lesson's runs, newest first, public
//	GET  /cus/{uid}/runs/latest | /runs/{id}       one run, public
//	GET  /cus/{uid}/annotations?kind=&status=&from=&to=
//	                                               the lesson's annotations (clips, ...) with their texts, by time;
//	                                               public: accepted only, other statuses with a key / from this host
//	PUT  /cus/{uid}/annotations/auto              an automatic annotation (a clip found in the lesson, ...) written,
//	                                               suggested or (sure) accepted: found again by its kind and origin,
//	                                               replaced while no person has touched it -> 201 created / 200 {result, annotation} (X-API-Key /
//	                                               this host)
//	GET  /annotations?origin=&kind=&status=&from=&to=
//	                                               the annotations made from origin in every lesson (a clip:
//	                                               mdb:<its unit uid> -> where it is); the rest as above
//	GET  /annotations/{id}                         one annotation; not accepted: 404 but with a key / from this host
//	GET  /annotations/{id}/revisions               every state it had
//	GET  /health
package api

import "net/http"

// Handler is the API with its middleware
func Handler(h *Handlers) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", h.Health)
	mux.HandleFunc("GET /cus", h.GetContentUnits)
	mux.HandleFunc("GET /cus/{uid}/content", h.GetContent)
	mux.HandleFunc("POST /cus/{uid}/markup", h.StartMarkup)
	mux.HandleFunc("GET /cus/{uid}/markup", h.GetMarkup)
	mux.HandleFunc("POST /cus/{uid}/rebuild", h.Rebuild)
	mux.HandleFunc("POST /cus/{uid}/speakers", h.RedoSpeakers)
	mux.HandleFunc("GET /cus/{uid}/timecode", h.GetTimecode)
	mux.HandleFunc("GET /cus/{uid}/locate", h.GetLocate)
	mux.HandleFunc("GET /cus/{uid}/text", h.GetText)
	mux.HandleFunc("GET /cus/{uid}/find", h.GetFind)
	mux.HandleFunc("GET /cus/{uid}/segments", h.GetSegments)
	mux.HandleFunc("GET /cus/{uid}/runs", h.GetRuns)
	mux.HandleFunc("GET /cus/{uid}/runs/{id}", h.GetRun)
	mux.HandleFunc("GET /cus/{uid}/annotations", h.GetAnnotations)
	mux.HandleFunc("PUT /cus/{uid}/annotations/auto", h.PutAutoAnnotation)
	mux.HandleFunc("GET /annotations", h.GetAnnotationsOf)
	mux.HandleFunc("GET /annotations/{id}", h.GetAnnotation)
	mux.HandleFunc("GET /annotations/{id}/revisions", h.GetAnnotationRevisions)
	return recoverAndLog(cors(mux))
}
