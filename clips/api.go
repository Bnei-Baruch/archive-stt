package clips

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Bnei-Baruch/archive-stt/models"
)

// ErrNoMarkup: the unit has no markup (in that language)
var ErrNoMarkup = errors.New("no markup")

// Get GETs the archive-stt path (base: the tunnel, or the service itself) into out (if not nil); ErrNoMarkup on 404
func Get(c *http.Client, base, agent, path string, out interface{}) error {
	req, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", agent)
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return ErrNoMarkup
	}
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return fmt.Errorf("GET %s: %d %s", path, res.StatusCode, strings.TrimSpace(string(b)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// PutAuto writes an automatic annotation (PUT /cus/{lesson}/annotations/auto); the result: created, updated,
// unchanged, kept. The network failing (a tunnel, a restart) is tried again a few times.
func PutAuto(c *http.Client, base, agent, lesson string, a *models.Annotation) (string, error) {
	body, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	var last error
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try*10) * time.Second)
		}
		req, err := http.NewRequest(http.MethodPut, base+"/cus/"+lesson+"/annotations/auto", strings.NewReader(string(body)))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", agent)
		res, err := c.Do(req)
		if err != nil {
			last = err
			continue
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode >= 500 {
			last = fmt.Errorf("%d %s", res.StatusCode, strings.TrimSpace(string(b)))
			continue
		}
		if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
			return "", fmt.Errorf("%d %s", res.StatusCode, strings.TrimSpace(string(b)))
		}
		var out struct {
			Result string `json:"result"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			return "", err
		}
		return out.Result, nil
	}
	return "", last
}
