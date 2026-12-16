// Command dockercheck statically checks a Dockerfile without Docker:
//
//   - every COPY/ADD source (not --from) exists under the build context and is not removed by .dockerignore
//   - every COPY --from=<stage> names a stage defined earlier in the file
//   - with -materialize DIR it replays the COPY/WORKDIR steps of one stage into DIR (DIR plays "/"),
//     so the exact `go build` / `npm run build` command of that stage can then be run natively against
//     only the files the image would contain.
//
// Usage (from the repository root):
//
//	go run scripts/dockercheck/main.go -dockerfile oracle/Dockerfile -context .
//	go run scripts/dockercheck/main.go -dockerfile oracle/Dockerfile -context . -stage build -materialize /tmp/oracle-root
//
// It understands the subset of Dockerfile syntax used in this repository (line continuations, flags
// before the arguments, exec-form ignored for COPY). It is not a full Dockerfile parser.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

type step struct {
	line    int
	stage   string
	op      string
	from    string
	args    []string
	workdir string // WORKDIR in effect (absolute, slash-separated)
}

func main() {
	df := flag.String("dockerfile", "", "path to the Dockerfile")
	ctx := flag.String("context", ".", "build context directory")
	stage := flag.String("stage", "", "stage to replay with -materialize")
	mat := flag.String("materialize", "", "directory to copy the stage's COPY steps into")
	flag.Parse()
	if *df == "" {
		fmt.Fprintln(os.Stderr, "usage: dockercheck -dockerfile F [-context DIR] [-stage S -materialize DIR]")
		os.Exit(2)
	}
	steps, stages, err := parse(*df)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		os.Exit(1)
	}
	ign := loadIgnore(*ctx, *df)
	bad := 0
	for _, s := range steps {
		if s.from != "" {
			if !stages[s.from] {
				fmt.Printf("%s:%d: COPY --from=%s: no such earlier stage\n", *df, s.line, s.from)
				bad++
			}
			continue
		}
		if len(s.args) < 2 {
			fmt.Printf("%s:%d: %s needs a source and a destination\n", *df, s.line, s.op)
			bad++
			continue
		}
		for _, src := range s.args[:len(s.args)-1] {
			files, err := expand(*ctx, src)
			switch {
			case err != nil:
				fmt.Printf("%s:%d: %s %q: %v\n", *df, s.line, s.op, src, err)
				bad++
			case len(files) == 0:
				fmt.Printf("%s:%d: %s %q: matches nothing in the build context %s (missing, or removed by .dockerignore)\n", *df, s.line, s.op, src, *ctx)
				bad++
			default:
				kept := 0
				for _, f := range files {
					if !ign.excluded(f) {
						kept++
					}
				}
				if kept == 0 {
					fmt.Printf("%s:%d: %s %q: every matching file is excluded by .dockerignore\n", *df, s.line, s.op, src)
					bad++
				}
			}
		}
	}
	if bad > 0 {
		fmt.Printf("%d problem(s) in %s\n", bad, *df)
		os.Exit(1)
	}
	fmt.Printf("OK %s: all %d COPY/ADD steps resolve against context %s\n", *df, len(steps), *ctx)
	if *mat != "" {
		if err := materialize(steps, *stage, *ctx, *mat, ign); err != nil {
			fmt.Fprintln(os.Stderr, "ERROR:", err)
			os.Exit(1)
		}
	}
}

func parse(file string) ([]step, map[string]bool, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	var logical []struct {
		n int
		s string
	}
	sc := bufio.NewScanner(f)
	var cur strings.Builder
	start, n := 0, 0
	for sc.Scan() {
		n++
		line := strings.TrimRight(sc.Text(), " \t")
		if cur.Len() == 0 {
			if t := strings.TrimSpace(line); t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			start = n
		} else if t := strings.TrimSpace(line); strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasSuffix(line, "\\") {
			cur.WriteString(strings.TrimSuffix(line, "\\") + " ")
			continue
		}
		cur.WriteString(line)
		logical = append(logical, struct {
			n int
			s string
		}{start, strings.TrimSpace(cur.String())})
		cur.Reset()
	}
	stages := map[string]bool{}
	var steps []step
	stage, workdir := "", "/"
	idx := -1
	for _, l := range logical {
		fields := strings.Fields(l.s)
		op := strings.ToUpper(fields[0])
		switch op {
		case "FROM":
			idx++
			stage = fmt.Sprint(idx)
			workdir = "/"
			for i, w := range fields {
				if strings.EqualFold(w, "AS") && i+1 < len(fields) {
					stage = fields[i+1]
				}
			}
			stages[stage] = true
			stages[fmt.Sprint(idx)] = true
		case "WORKDIR":
			if len(fields) > 1 {
				workdir = resolve(workdir, fields[1])
			}
		case "COPY", "ADD":
			s := step{line: l.n, stage: stage, op: op, workdir: workdir}
			var args []string
			for _, w := range fields[1:] {
				switch {
				case strings.HasPrefix(w, "--from="):
					s.from = strings.TrimPrefix(w, "--from=")
				case strings.HasPrefix(w, "--"):
				default:
					args = append(args, w)
				}
			}
			s.args = args
			steps = append(steps, s)
		}
	}
	return steps, stages, sc.Err()
}

func resolve(workdir, p string) string {
	if strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	return path.Clean(path.Join(workdir, p))
}

// expand returns context-relative files matching src (a file, a directory tree or a glob).
func expand(ctxDir, src string) ([]string, error) {
	src = strings.TrimPrefix(path.Clean(src), "./")
	if src == "." {
		src = ""
	}
	matches, err := filepath.Glob(filepath.Join(ctxDir, filepath.FromSlash(src)))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range matches {
		_ = filepath.WalkDir(m, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(ctxDir, p)
			out = append(out, filepath.ToSlash(rel))
			return nil
		})
	}
	return out, nil
}

type ignoreList struct{ rules []rule }
type rule struct {
	re  *regexp.Regexp
	neg bool
}

func loadIgnore(ctxDir, dockerfile string) *ignoreList {
	// BuildKit prefers <Dockerfile>.dockerignore next to the Dockerfile over <context>/.dockerignore.
	cands := []string{dockerfile + ".dockerignore", filepath.Join(ctxDir, ".dockerignore")}
	var data []byte
	for _, c := range cands {
		if b, err := os.ReadFile(c); err == nil {
			data = b
			break
		}
	}
	il := &ignoreList{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		neg := strings.HasPrefix(line, "!")
		line = strings.TrimPrefix(line, "!")
		line = strings.TrimPrefix(path.Clean(line), "/")
		il.rules = append(il.rules, rule{re: globToRegexp(line), neg: neg})
	}
	return il
}

func globToRegexp(g string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(g); i++ {
		switch c := g[i]; {
		case c == '*' && i+1 < len(g) && g[i+1] == '*':
			if i+2 < len(g) && g[i+2] == '/' {
				b.WriteString("(?:.*/)?")
				i += 2
			} else {
				b.WriteString(".*")
				i++
			}
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// excluded reports whether the context-relative file is dropped by .dockerignore.
func (il *ignoreList) excluded(file string) bool {
	ex := false
	for _, r := range il.rules {
		hit := false
		for p := file; p != "." && p != "/" && p != ""; p = path.Dir(p) {
			if r.re.MatchString(p) {
				hit = true
				break
			}
		}
		if hit {
			ex = !r.neg
		}
	}
	return ex
}

func materialize(steps []step, stage, ctxDir, root string, ign *ignoreList) error {
	if stage == "" {
		return fmt.Errorf("-materialize needs -stage")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	n := 0
	for _, s := range steps {
		if s.stage != stage || s.from != "" {
			continue
		}
		dest := resolve(s.workdir, s.args[len(s.args)-1])
		destIsDir := strings.HasSuffix(s.args[len(s.args)-1], "/") || len(s.args) > 2 || dest == s.workdir
		for _, src := range s.args[:len(s.args)-1] {
			cs := strings.TrimPrefix(path.Clean(src), "./")
			if cs == "." {
				cs = ""
			}
			full := filepath.Join(ctxDir, filepath.FromSlash(cs))
			files, _ := expand(ctxDir, src)
			isDir := false
			if st, err := os.Stat(full); err == nil && st.IsDir() {
				isDir = true
			}
			for _, f := range files {
				if ign.excluded(f) {
					continue
				}
				var target string
				switch {
				case isDir:
					target = path.Join(dest, strings.TrimPrefix(strings.TrimPrefix(f, cs), "/"))
				case destIsDir:
					target = path.Join(dest, path.Base(f))
				default:
					target = dest
				}
				out := filepath.Join(root, filepath.FromSlash(target))
				if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
					return err
				}
				b, err := os.ReadFile(filepath.Join(ctxDir, filepath.FromSlash(f)))
				if err != nil {
					return err
				}
				if err := os.WriteFile(out, b, 0o644); err != nil {
					return err
				}
				n++
			}
		}
	}
	fmt.Printf("materialized %d files of stage %q into %s\n", n, stage, root)
	return nil
}
