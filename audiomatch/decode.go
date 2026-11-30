package audiomatch

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strings"
)

// Decode is the sound of a media file or URL (audio or video: its audio track) as 16 kHz mono float32, by ffmpeg,
// read as it comes (a 1.5 h lesson is ~345 MB). A URL may only be read over http(s): ffmpeg is not let to open
// local files through it (a crafted playlist).
func Decode(ctx context.Context, source string) ([]float32, error) {
	protocols := "file"
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		protocols = "http,https,tcp,tls"
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-protocol_whitelist", protocols, "-v", "error",
		"-i", source, "-vn", "-ac", "1", "-ar", fmt.Sprint(SR), "-f", "f32le", "-")
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %w", err)
	}
	var pcm []float32
	r := bufio.NewReaderSize(stdout, 1<<20)
	var buf [4]byte
	for {
		if _, err = io.ReadFull(r, buf[:]); err != nil {
			break
		}
		pcm = append(pcm, math.Float32frombits(binary.LittleEndian.Uint32(buf[:])))
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		_ = cmd.Wait()
		return nil, fmt.Errorf("ffmpeg %s: reading: %w", source, err)
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		return nil, fmt.Errorf("ffmpeg %s: %v: %s", source, err, msg)
	}
	return pcm, nil
}
