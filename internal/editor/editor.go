package editor

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/sec"
)

type ReadResult struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	From       int    `json:"from"`
	To         int    `json:"to"`
	LinesCount int    `json:"lines_count"`
	TotalLines int    `json:"total_lines"`
	EOL        string `json:"eol"`
	IsBinary   bool   `json:"is_binary"`
	Text       string `json:"text"`
	ModUnix    int64  `json:"mod_unix"`
}

func ReadLines(cfg config.Config, rel string, from, maxLines int) (ReadResult, error) {
	abs, cleanRel, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return ReadResult{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return ReadResult{}, err
	}
	if info.IsDir() {
		return ReadResult{}, errors.New("tidak bisa membuka folder sebagai teks")
	}
	f, err := os.Open(abs)
	if err != nil {
		return ReadResult{}, err
	}
	defer f.Close()

	probe := make([]byte, 2048)
	nProbe, _ := f.Read(probe)
	isBin := bytes.IndexByte(probe[:nProbe], 0) >= 0
	eol := "LF"
	if bytes.Contains(probe[:nProbe], []byte("\r\n")) {
		eol = "CRLF"
	}
	if isBin {
		return ReadResult{
			Path:     cleanRel,
			Size:     info.Size(),
			IsBinary: true,
			EOL:      eol,
			ModUnix:  info.ModTime().Unix(),
		}, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return ReadResult{}, err
	}

	if from < 1 {
		from = 1
	}
	if maxLines <= 0 {
		maxLines = 400
	}
	if maxLines > 20000 {
		maxLines = 20000
	}
	endTarget := from + maxLines - 1

	br := bufio.NewReaderSize(f, 64*1024)
	var b strings.Builder
	lineNo := 0
	taken := 0
	lastTaken := from - 1
	for {
		chunk, rerr := br.ReadString('\n')
		if len(chunk) > 0 {
			lineNo++
			if lineNo >= from && lineNo <= endTarget {
				cleanLine := strings.TrimSuffix(chunk, "\n")
				cleanLine = strings.TrimSuffix(cleanLine, "\r")
				if taken > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(cleanLine)
				taken++
				lastTaken = lineNo
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return ReadResult{}, rerr
		}
	}
	if taken == 0 {
		lastTaken = from - 1
	}
	return ReadResult{
		Path:       cleanRel,
		Size:       info.Size(),
		From:       from,
		To:         lastTaken,
		LinesCount: taken,
		TotalLines: lineNo,
		EOL:        eol,
		IsBinary:   false,
		Text:       b.String(),
		ModUnix:    info.ModTime().Unix(),
	}, nil
}

type SearchHit struct {
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	Preview string `json:"preview"`
}

func Search(cfg config.Config, rel, query string, matchCase, wholeWord bool, limit int) ([]SearchHit, error) {
	if query == "" {
		return []SearchHit{}, nil
	}
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 300 {
		limit = 100
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	needle := query
	if !matchCase {
		needle = strings.ToLower(query)
	}
	br := bufio.NewReaderSize(f, 64*1024)
	hits := []SearchHit{}
	lineNo := 0
	for len(hits) < limit {
		raw, rerr := br.ReadString('\n')
		if len(raw) > 0 {
			lineNo++
			line := strings.TrimRight(raw, "\r\n")
			hay := line
			if !matchCase {
				hay = strings.ToLower(line)
			}
			idx := findMatch(hay, needle, wholeWord)
			if idx >= 0 {
				preview := line
				if len(preview) > 160 {
					start := idx - 40
					if start < 0 {
						start = 0
					}
					end := start + 160
					if end > len(preview) {
						end = len(preview)
					}
					preview = preview[start:end]
				}
				hits = append(hits, SearchHit{Line: lineNo, Col: idx + 1, Preview: preview})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}
	return hits, nil
}

func findMatch(hay, needle string, wholeWord bool) int {
	offset := 0
	for {
		i := strings.Index(hay[offset:], needle)
		if i < 0 {
			return -1
		}
		pos := offset + i
		if !wholeWord {
			return pos
		}
		leftOk := pos == 0
		if !leftOk {
			r, _ := utf8.DecodeLastRuneInString(hay[:pos])
			leftOk = !isWordChar(r)
		}
		end := pos + len(needle)
		rightOk := end >= len(hay)
		if !rightOk {
			r, _ := utf8.DecodeRuneInString(hay[end:])
			rightOk = !isWordChar(r)
		}
		if leftOk && rightOk {
			return pos
		}
		offset = pos + 1
	}
}

func isWordChar(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func Save(cfg config.Config, rel, mode, text string, from, to int, eol string) (int64, error) {
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return 0, err
	}
	if info.IsDir() {
		return 0, errors.New("target adalah direktori")
	}
	lineSep := "\n"
	if eol == "CRLF" {
		lineSep = "\r\n"
	}

	dir := filepath.Dir(abs)
	tmp, err := os.CreateTemp(dir, ".edit-*.tmp")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	bw := bufio.NewWriterSize(tmp, 64*1024)
	if mode == "range" && from >= 1 && to >= from-1 {
		in, err := os.Open(abs)
		if err != nil {
			_ = tmp.Close()
			return 0, err
		}
		br := bufio.NewReaderSize(in, 64*1024)
		lineNo := 0
		inserted := false
		for {
			raw, rerr := br.ReadString('\n')
			if len(raw) > 0 {
				lineNo++
				if lineNo == from {
					writeNormalized(bw, text, lineSep)
					if len(text) > 0 && rerr != io.EOF {
						_, _ = bw.WriteString(lineSep)
					}
					inserted = true
				}
				if lineNo < from || lineNo > to {
					_, _ = bw.WriteString(raw)
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				_ = in.Close()
				_ = tmp.Close()
				return 0, rerr
			}
		}
		_ = in.Close()
		if !inserted {
			writeNormalized(bw, text, lineSep)
		}
	} else {
		writeNormalized(bw, text, lineSep)
	}

	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return 0, err
	}
	cleanup = false

	ni, err := os.Stat(abs)
	if err != nil {
		return 0, nil
	}
	return ni.Size(), nil
}

func writeNormalized(w *bufio.Writer, text, sep string) {
	if text == "" {
		return
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if sep != "\n" {
		text = strings.ReplaceAll(text, "\n", sep)
	}
	_, _ = w.WriteString(text)
}

func Backup(cfg config.Config, rel string) (string, error) {
	abs, cleanRel, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", errors.New("backup hanya untuk file")
	}
	stamp := time.Now().Format("20060102-150405")
	bakName := fmt.Sprintf("%s.%s.bak", filepath.Base(abs), stamp)
	dstAbs := filepath.Join(filepath.Dir(abs), bakName)
	in, err := os.Open(abs)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dstAbs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dstAbs)
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	dir := filepath.ToSlash(filepath.Dir(cleanRel))
	if dir == "." {
		return bakName, nil
	}
	return dir + "/" + bakName, nil
}

func ListBackups(cfg config.Config, rel string) ([]string, error) {
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(abs)
	prefix := filepath.Base(abs) + "."
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		n := de.Name()
		if strings.HasPrefix(n, prefix) && strings.HasSuffix(n, ".bak") {
			out = append(out, n)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}

func RestoreBackup(cfg config.Config, rel, backupName string) error {
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return err
	}
	validBak, err := sec.ValidateName(backupName)
	if err != nil {
		return err
	}
	prefix := filepath.Base(abs) + "."
	if !strings.HasPrefix(validBak, prefix) || !strings.HasSuffix(validBak, ".bak") {
		return errors.New("nama file backup tidak cocok")
	}
	dir := filepath.Dir(abs)
	bakAbs := filepath.Join(dir, validBak)
	bakInfo, err := os.Stat(bakAbs)
	if err != nil {
		return err
	}
	in, err := os.Open(bakAbs)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp, err := os.CreateTemp(dir, ".restore-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(bakInfo.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return err
	}
	cleanup = false
	return nil
}

type DiffLine struct {
	Type    string `json:"type"` // "eq", "add", "del"
	OldLine int    `json:"old_line,omitempty"`
	NewLine int    `json:"new_line,omitempty"`
	Text    string `json:"text"`
}

func DiffBackup(cfg config.Config, rel, backupName string) ([]DiffLine, int, int, error) {
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return nil, 0, 0, err
	}
	validBak, err := sec.ValidateName(backupName)
	if err != nil {
		return nil, 0, 0, err
	}
	prefix := filepath.Base(abs) + "."
	if !strings.HasPrefix(validBak, prefix) || !strings.HasSuffix(validBak, ".bak") {
		return nil, 0, 0, errors.New("nama file backup tidak cocok")
	}
	bakAbs := filepath.Join(filepath.Dir(abs), validBak)

	const maxDiffBytes = 1024 * 1024 // 1 MB guard untuk RAM OpenWrt
	oldBytes, err := os.ReadFile(bakAbs)
	if err != nil {
		return nil, 0, 0, err
	}
	newBytes, err := os.ReadFile(abs)
	if err != nil {
		return nil, 0, 0, err
	}
	if len(oldBytes) > maxDiffBytes || len(newBytes) > maxDiffBytes {
		return nil, 0, 0, errors.New("file terlalu besar untuk diff (>1 MB)")
	}
	if bytes.IndexByte(oldBytes, 0) >= 0 || bytes.IndexByte(newBytes, 0) >= 0 {
		return nil, 0, 0, errors.New("diff hanya mendukung file teks")
	}

	splitLines := func(b []byte) []string {
		if len(b) == 0 {
			return []string{}
		}
		s := strings.ReplaceAll(string(b), "\r\n", "\n")
		return strings.Split(s, "\n")
	}

	oldLines := splitLines(oldBytes)
	newLines := splitLines(newBytes)

	// Trim common prefix & suffix agar tabel LCS sekecil mungkin.
	start := 0
	for start < len(oldLines) && start < len(newLines) && oldLines[start] == newLines[start] {
		start++
	}
	endOld := len(oldLines)
	endNew := len(newLines)
	for endOld > start && endNew > start && oldLines[endOld-1] == newLines[endNew-1] {
		endOld--
		endNew--
	}

	var out []DiffLine
	added := 0
	removed := 0

	for i := 0; i < start; i++ {
		out = append(out, DiffLine{Type: "eq", OldLine: i + 1, NewLine: i + 1, Text: oldLines[i]})
	}

	midOld := oldLines[start:endOld]
	midNew := newLines[start:endNew]
	m, n := len(midOld), len(midNew)

	if m == 0 && n == 0 {
		// Tidak ada perubahan
	} else if m*n > 2_000_000 {
		for i, l := range midOld {
			out = append(out, DiffLine{Type: "del", OldLine: start + i + 1, Text: l})
			removed++
		}
		for j, l := range midNew {
			out = append(out, DiffLine{Type: "add", NewLine: start + j + 1, Text: l})
			added++
		}
	} else {
		dp := make([][]int, m+1)
		for i := range dp {
			dp[i] = make([]int, n+1)
		}
		for i := m - 1; i >= 0; i-- {
			for j := n - 1; j >= 0; j-- {
				if midOld[i] == midNew[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else if dp[i+1][j] >= dp[i][j+1] {
					dp[i][j] = dp[i+1][j]
				} else {
					dp[i][j] = dp[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < m && j < n {
			if midOld[i] == midNew[j] {
				out = append(out, DiffLine{Type: "eq", OldLine: start + i + 1, NewLine: start + j + 1, Text: midOld[i]})
				i++
				j++
			} else if dp[i+1][j] >= dp[i][j+1] {
				out = append(out, DiffLine{Type: "del", OldLine: start + i + 1, Text: midOld[i]})
				removed++
				i++
			} else {
				out = append(out, DiffLine{Type: "add", NewLine: start + j + 1, Text: midNew[j]})
				added++
				j++
			}
		}
		for ; i < m; i++ {
			out = append(out, DiffLine{Type: "del", OldLine: start + i + 1, Text: midOld[i]})
			removed++
		}
		for ; j < n; j++ {
			out = append(out, DiffLine{Type: "add", NewLine: start + j + 1, Text: midNew[j]})
			added++
		}
	}

	tail := len(oldLines) - endOld
	for k := 0; k < tail; k++ {
		out = append(out, DiffLine{
			Type:    "eq",
			OldLine: endOld + k + 1,
			NewLine: endNew + k + 1,
			Text:    oldLines[endOld+k],
		})
	}
	if out == nil {
		out = []DiffLine{}
	}
	return out, added, removed, nil
}
