package main

import (
	"bufio"
	"context"
	"io"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// One bounded walk for the entire directory, independent of the number of entries.
func (r *Repository) loadHistory(ctx context.Context, storage, rev string) {
	sort.SliceStable(r.Files, func(i, j int) bool { return r.Files[i].Folder && !r.Files[j].Folder })
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	args := []string{"--git-dir=" + repo(storage), "--literal-pathspecs", "log", "--topo-order", "--diff-merges=combined", "--no-renames", "--name-only", "-z", "--format=%x00%h %cs %s", rev, "--"}
	if r.Path != "" {
		args = append(args, r.Path)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return
	}
	r.readHistory(io.LimitReader(out, 4<<20))
	cancel()
	out.Close()
	cmd.Wait()
}

func (r *Repository) readHistory(in io.Reader) {
	pending := map[string]bool{}
	for _, f := range r.Files {
		pending[f.Name] = true
	}
	r.Last = map[string]Commit{}
	prefix := ""
	if r.Path != "" {
		prefix = r.Path + "/"
	}
	reader := bufio.NewReaderSize(in, 64<<10)
	var c Commit
	first := false
	for len(pending) > 0 {
		token, err := reader.ReadSlice(0)
		if err != nil {
			return
		}
		if len(token) == 1 {
			header, err := reader.ReadSlice(0)
			if err != nil {
				return
			}
			fields := strings.SplitN(string(header[:len(header)-1]), " ", 3)
			if len(fields) != 3 {
				return
			}
			c = Commit{fields[0], fields[1], fields[2]}
			first = true
			continue
		}
		path := string(token[:len(token)-1])
		// Git inserts a newline before the first filename after each pretty header.
		if first {
			path = strings.TrimPrefix(path, "\n")
			first = false
		}
		relative, ok := strings.CutPrefix(path, prefix)
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(relative, "/")
		if pending[name] {
			r.Last[name] = c
			delete(pending, name)
		}
	}
}
