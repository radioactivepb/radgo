//go:build ignore

// migrate-issues copies the open issues of radon/radlib-go and radon/radui-go
// into radon/radgo on Forgejo.
//
// Usage:
//
//	go run scripts/migrate-issues.go [-dry-run=true] [-out docs/issue-map.md]
//	go run scripts/migrate-issues.go -dry-run=false -yes
//
// The old repos are read only: this program sends only GET requests to them.
// Writes go only to radon/radgo. The token comes from RADON_GIT_TOKEN.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
	_ "time/tzdata"
)

const (
	apiBase = "https://git.radon.win/api/v1"
	owner   = "radon"
	target  = "radgo"
	pageLim = 50
)

var oldRepos = []string{"radlib-go", "radui-go"}

// short tag used for the label and the map file.
var repoTag = map[string]string{"radlib-go": "radlib", "radui-go": "radui"}

var milestoneMap = map[string]string{
	"v2.0.1":       "v0.2.1",
	"v2.1.0":       "v0.3.0",
	"v2.2.0":       "v0.4.0",
	"v2.x-backlog": "backlog",
}

const desktopMilestone = "Desktop: macOS, Windows, Linux"

type label struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

type milestone struct {
	ID          int64   `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	State       string  `json:"state"`
	DueOn       *string `json:"due_on"`
	OpenIssues  int     `json:"open_issues"`
}

type user struct {
	Login string `json:"login"`
}

type issue struct {
	Number    int        `json:"number"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	State     string     `json:"state"`
	CreatedAt time.Time  `json:"created_at"`
	User      *user      `json:"user"`
	Labels    []label    `json:"labels"`
	Milestone *milestone `json:"milestone"`
	Assignees []user     `json:"assignees"`
	PullReq   any        `json:"pull_request"`
}

type comment struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	User      *user     `json:"user"`
}

var (
	token  string
	client = &http.Client{Timeout: 60 * time.Second}
	reads  int
	writes int
	ct     *time.Location
)

func fatalf(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "error: "+f+"\n", a...)
	os.Exit(1)
}

// call performs one API request with no write recheck.
func call(method, path string, body, out any) { callCheck(method, path, body, out, nil) }

// callCheck performs one API request. It refuses any write outside radon/radgo.
//
// Retry rules:
//   - GET is retried on 429, 5xx and network errors.
//   - Any other method is retried only after a 429 (the server did not apply
//     it). A timeout or 5xx on a write is fatal, because the server may have
//     applied it: re-run the program and it will resume.
//   - Before a write is retried, recheck (if set) is called. If it returns
//     true, the thing already exists, and the write is not sent again.
func callCheck(method, path string, body, out any, recheck func() bool) {
	if method != http.MethodGet && !strings.HasPrefix(path, "/repos/"+owner+"/"+target+"/") {
		fatalf("refusing %s %s: writes are only allowed on %s/%s", method, path, owner, target)
	}
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			fatalf("marshal: %v", err)
		}
		payload = b
	}
	for attempt := 0; ; attempt++ {
		if attempt > 0 && method != http.MethodGet && recheck != nil && recheck() {
			return
		}
		var rdr io.Reader
		if payload != nil {
			rdr = bytes.NewReader(payload)
		}
		req, _ := http.NewRequest(method, apiBase+path, rdr)
		req.Header.Set("Authorization", "token "+token)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err == nil {
			data, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			switch {
			case resp.StatusCode == 429:
				err = fmt.Errorf("HTTP 429")
			case resp.StatusCode >= 500 && method == http.MethodGet:
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			case resp.StatusCode >= 500:
				fatalf("%s %s: HTTP %d, not retried because the write may have been applied; re-run to resume: %s", method, path, resp.StatusCode, truncate(string(data), 300))
			case resp.StatusCode >= 300:
				fatalf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, truncate(string(data), 300))
			default:
				if method == http.MethodGet {
					reads++
				} else {
					writes++
				}
				if out != nil {
					if e := json.Unmarshal(data, out); e != nil {
						fatalf("%s %s: decode: %v", method, path, e)
					}
				}
				return
			}
		} else if method != http.MethodGet {
			fatalf("%s %s: %v (not retried because the write may have been applied; re-run to resume)", method, path, err)
		}
		if attempt >= 5 {
			fatalf("%s %s: %v", method, path, err)
		}
		time.Sleep(time.Duration(attempt+1) * 2 * time.Second)
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// getAll pages through a list endpoint until a short page.
func getAll[T any](path string, query url.Values) []T {
	var all []T
	for page := 1; ; page++ {
		q := url.Values{}
		for k, v := range query {
			q[k] = v
		}
		q.Set("page", fmt.Sprint(page))
		q.Set("limit", fmt.Sprint(pageLim))
		var got []T
		call("GET", path+"?"+q.Encode(), nil, &got)
		all = append(all, got...)
		if len(got) < pageLim {
			return all
		}
	}
}

func repoPath(repo string) string { return "/repos/" + owner + "/" + repo }

func ctTime(t time.Time) string { return t.In(ct).Format("2006-01-02 15:04 MST") }
func ctDate(t time.Time) string { return t.In(ct).Format("2006-01-02") }

func login(u *user) string {
	if u == nil || u.Login == "" {
		return "unknown"
	}
	return u.Login
}

func normColor(c string) string {
	if c != "" && !strings.HasPrefix(c, "#") {
		return "#" + c
	}
	return c
}

func issueMarker(repo string, n int) string {
	return fmt.Sprintf("Moved from %s/%s#%d", owner, repo, n)
}

// commentMarker is the hidden marker added to every copied comment.
func commentMarker(repo string, n int, id int64) string {
	return fmt.Sprintf("<!-- moved-comment %s/%s#%d/%d -->", owner, repo, n, id)
}

// findMoved maps the "Moved from radon/<repo>#N" marker to the radgo number.
func findMoved(issues []issue) map[string]int {
	m := map[string]int{}
	for _, is := range issues {
		for _, line := range strings.Split(is.Body, "\n") {
			if strings.HasPrefix(line, "Moved from radon/") {
				if i := strings.Index(line, " ("); i > 0 {
					m[line[:i]] = is.Number
				}
			}
		}
	}
	return m
}

// commentsOf returns the bodies of all radgo comments on issue n, joined.
// It always reads from the server.
func commentsOf(n int) string {
	var sb strings.Builder
	for _, c := range getAll[comment](fmt.Sprintf("%s/issues/%d/comments", repoPath(target), n), nil) {
		sb.WriteString(c.Body)
		sb.WriteString("\n")
	}
	return sb.String()
}

func main() {
	dry := flag.Bool("dry-run", true, "only read; do not write anything")
	yes := flag.Bool("yes", false, "confirm a real run (needed with -dry-run=false)")
	out := flag.String("out", "docs/issue-map.md", "path of the issue map file")
	flag.Parse()
	if !*dry && !*yes {
		fatalf("a real run needs -dry-run=false -yes")
	}
	token = os.Getenv("RADON_GIT_TOKEN")
	if token == "" {
		fatalf("RADON_GIT_TOKEN is not set")
	}
	var err error
	if ct, err = time.LoadLocation("America/Chicago"); err != nil {
		fatalf("time zone: %v", err)
	}

	// 1. Read the old repos.
	type oldData struct {
		labels     []label
		milestones []milestone
		issues     []issue
		comments   map[int][]comment
	}
	old := map[string]*oldData{}
	for _, r := range oldRepos {
		d := &oldData{comments: map[int][]comment{}}
		d.labels = getAll[label](repoPath(r)+"/labels", nil)
		d.milestones = getAll[milestone](repoPath(r)+"/milestones", url.Values{"state": {"all"}})
		for _, is := range getAll[issue](repoPath(r)+"/issues", url.Values{"state": {"open"}, "type": {"issues"}}) {
			if is.PullReq == nil && is.State == "open" {
				d.issues = append(d.issues, is)
			}
		}
		sort.Slice(d.issues, func(i, j int) bool { return d.issues[i].Number < d.issues[j].Number })
		for _, is := range d.issues {
			d.comments[is.Number] = getAll[comment](fmt.Sprintf("%s/issues/%d/comments", repoPath(r), is.Number), nil)
		}
		old[r] = d
	}

	// Current state of radgo.
	rgLabels := getAll[label](repoPath(target)+"/labels", nil)
	rgMilestones := getAll[milestone](repoPath(target)+"/milestones", url.Values{"state": {"all"}})
	rgIssues := getAll[issue](repoPath(target)+"/issues", url.Values{"state": {"all"}})
	rgAssignees := getAll[user](repoPath(target)+"/assignees", nil)
	assignable := map[string]bool{}
	for _, u := range rgAssignees {
		assignable[strings.ToLower(u.Login)] = true
	}

	// 2. Labels wanted on radgo.
	type labelWant struct {
		label
		note string
	}
	var wanted []labelWant
	seen := map[string]int{}
	var notes []string
	for _, r := range oldRepos {
		for _, l := range old[r].labels {
			if i, ok := seen[l.Name]; ok {
				w := wanted[i]
				if normColor(w.Color) != normColor(l.Color) || w.Description != l.Description {
					notes = append(notes, fmt.Sprintf("label %q differs in %s (color %s, description %q); kept the radlib-go values", l.Name, r, l.Color, l.Description))
				}
				continue
			}
			seen[l.Name] = len(wanted)
			wanted = append(wanted, labelWant{label: l})
		}
	}
	for _, x := range []label{
		{Name: "radlib", Color: "#1d76db", Description: "Moved from radlib-go"},
		{Name: "radui", Color: "#0e8a16", Description: "Moved from radui-go"},
		{Name: "desktop", Color: "#5319e7", Description: "Desktop platform work (macOS, Windows, Linux)"},
	} {
		if _, ok := seen[x.Name]; !ok {
			seen[x.Name] = len(wanted)
			wanted = append(wanted, labelWant{label: x})
		}
	}
	labelID := map[string]int64{}
	for _, l := range rgLabels {
		labelID[l.Name] = l.ID
	}
	labelKnown := map[string]bool{} // exists now or will be created
	for n := range labelID {
		labelKnown[n] = true
	}
	var labelsToCreate []label
	for _, w := range wanted {
		labelKnown[w.Name] = true
		if _, ok := labelID[w.Name]; !ok {
			labelsToCreate = append(labelsToCreate, w.label)
		}
	}

	// 3. Milestones wanted on radgo.
	msID := map[string]int64{}
	for _, m := range rgMilestones {
		msID[m.Title] = m.ID
	}
	type msWant struct {
		title, desc string
		due         *string
	}
	var msWanted []msWant
	msSeen := map[string]bool{}
	msKnown := map[string]bool{}
	for t := range msID {
		msKnown[t] = true
	}
	unmapped := map[string]int{} // "repo: title" -> open issue count
	for _, r := range oldRepos {
		for _, m := range old[r].milestones {
			if m.Title == desktopMilestone {
				continue
			}
			nt, ok := milestoneMap[m.Title]
			if !ok {
				if m.OpenIssues > 0 {
					unmapped[r+": "+m.Title] = m.OpenIssues
				}
				continue
			}
			if msSeen[nt] {
				continue
			}
			msSeen[nt] = true
			msKnown[nt] = true
			msWanted = append(msWanted, msWant{nt, m.Description, m.DueOn})
		}
	}
	var msToCreate []msWant
	for _, w := range msWanted {
		if _, ok := msID[w.title]; !ok {
			msToCreate = append(msToCreate, w)
		}
	}

	// Existing moved issues, by marker.
	existing := findMoved(rgIssues)
	next := 1
	for _, is := range rgIssues {
		if is.Number >= next {
			next = is.Number + 1
		}
	}
	rgCount := len(rgIssues)

	// 4. Plan every issue and validate everything before any write.
	type row struct {
		repo   string
		oldNum int
		title  string
		newNum int
		skip   bool
	}
	type planned struct {
		repo      string
		is        issue
		marker    string
		rowIdx    int
		exists    bool
		names     []string
		ms        string
		assignees []string
		body      string
		missing   []comment // comments not yet on radgo, in order
	}
	var rows []row
	var plan []*planned
	commentCount := map[string]int{}
	issueCount := map[string]int{}
	missingAssignees := map[string]bool{}
	var assigneeNotes []string
	var problems []string
	for _, r := range oldRepos {
		for _, is := range old[r].issues {
			p := &planned{repo: r, is: is, marker: issueMarker(r, is.Number)}
			cs := old[r].comments[is.Number]
			if n, ok := existing[p.marker]; ok {
				p.exists = true
				rows = append(rows, row{r, is.Number, is.Title, n, true})
				have := commentsOf(n)
				for _, c := range cs {
					if !strings.Contains(have, commentMarker(r, is.Number, c.ID)) {
						p.missing = append(p.missing, c)
					}
				}
			} else {
				num := next
				next++
				issueCount[r]++
				rows = append(rows, row{r, is.Number, is.Title, num, false})
				p.missing = cs
			}
			p.rowIdx = len(rows) - 1
			commentCount[r] += len(p.missing)

			for _, l := range is.Labels {
				p.names = append(p.names, l.Name)
			}
			p.names = append(p.names, repoTag[r])
			if is.Milestone != nil {
				if is.Milestone.Title == desktopMilestone {
					p.names = append(p.names, "desktop")
				} else if nt, ok := milestoneMap[is.Milestone.Title]; ok {
					p.ms = nt
				}
			}
			for _, n := range p.names {
				if !labelKnown[n] {
					problems = append(problems, fmt.Sprintf("%s#%d: label %q cannot be resolved (not on radgo and not in the old repo's labels)", r, is.Number, n))
				}
			}
			if p.ms != "" && !msKnown[p.ms] {
				problems = append(problems, fmt.Sprintf("%s#%d: milestone %q cannot be resolved", r, is.Number, p.ms))
			}
			for _, a := range is.Assignees {
				if assignable[strings.ToLower(a.Login)] {
					p.assignees = append(p.assignees, a.Login)
				} else {
					missingAssignees[a.Login] = true
					assigneeNotes = append(assigneeNotes, fmt.Sprintf("%s#%d: assignee %s not found on radgo", r, is.Number, a.Login))
				}
			}
			footer := fmt.Sprintf("%s (opened %s by %s).", p.marker, ctDate(is.CreatedAt), login(is.User))
			body := strings.TrimRight(is.Body, "\n ")
			if body != "" {
				body += "\n\n"
			}
			p.body = body + "---\n\n" + footer
			plan = append(plan, p)
		}
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(os.Stderr, "problem: "+p)
		}
		fatalf("%d problem(s) found; nothing was written", len(problems))
	}

	// Write phase (real run only).
	if *dry {
		writes += len(labelsToCreate) + len(msToCreate)
		for _, p := range plan {
			if !p.exists {
				writes++
			}
			writes += len(p.missing)
		}
	} else {
		for _, l := range labelsToCreate {
			l := l
			var created label
			callCheck("POST", repoPath(target)+"/labels", map[string]string{
				"name": l.Name, "color": normColor(l.Color), "description": l.Description}, &created,
				func() bool {
					for _, x := range getAll[label](repoPath(target)+"/labels", nil) {
						if x.Name == l.Name {
							created = x
							return true
						}
					}
					return false
				})
			labelID[l.Name] = created.ID
		}
		for _, w := range msToCreate {
			w := w
			var created milestone
			body := map[string]any{"title": w.title, "description": w.desc}
			if w.due != nil {
				body["due_on"] = *w.due
			}
			callCheck("POST", repoPath(target)+"/milestones", body, &created, func() bool {
				for _, x := range getAll[milestone](repoPath(target)+"/milestones", url.Values{"state": {"all"}}) {
					if x.Title == w.title {
						created = x
						return true
					}
				}
				return false
			})
			msID[w.title] = created.ID
		}
		for _, p := range plan {
			p := p
			num := rows[p.rowIdx].newNum
			if !p.exists {
				var ids []int64
				for _, n := range p.names {
					id, ok := labelID[n]
					if !ok || id == 0 {
						fatalf("label %q has no id", n)
					}
					ids = append(ids, id)
				}
				req := map[string]any{"title": p.is.Title, "body": p.body, "labels": ids}
				if len(p.assignees) > 0 {
					req["assignees"] = p.assignees
				}
				if p.ms != "" {
					req["milestone"] = msID[p.ms]
				}
				var created issue
				callCheck("POST", repoPath(target)+"/issues", req, &created, func() bool {
					all := getAll[issue](repoPath(target)+"/issues", url.Values{"state": {"all"}})
					if n, ok := findMoved(all)[p.marker]; ok {
						created.Number = n
						return true
					}
					return false
				})
				if created.Number != num {
					fmt.Printf("note: %s#%d became radgo#%d (predicted %d)\n", p.repo, p.is.Number, created.Number, num)
					rows[p.rowIdx].newNum = created.Number
					next = created.Number + 1
				}
				num = created.Number
			}
			for _, c := range p.missing {
				c := c
				mk := commentMarker(p.repo, p.is.Number, c.ID)
				cb := fmt.Sprintf("**%s**, %s:\n\n%s\n\n%s", login(c.User), ctTime(c.CreatedAt), c.Body, mk)
				callCheck("POST", fmt.Sprintf("%s/issues/%d/comments", repoPath(target), num), map[string]string{"body": cb}, nil,
					func() bool { return strings.Contains(commentsOf(num), mk) })
			}
		}
	}

	// 5. Map file.
	var sb strings.Builder
	now := time.Now().In(ct).Format("2006-01-02 15:04 MST")
	sb.WriteString("# Issue map: radlib-go and radui-go to radgo\n\n")
	sb.WriteString("This table lists the open issues moved from radon/radlib-go and radon/radui-go into radon/radgo.\n")
	if *dry {
		sb.WriteString(fmt.Sprintf("Generated %s by `scripts/migrate-issues.go` in dry-run mode. New numbers are predicted (dry run). radgo had %d issues when this was generated.\n\n", now, rgCount))
	} else {
		sb.WriteString(fmt.Sprintf("Generated %s by `scripts/migrate-issues.go`.\n\n", now))
	}
	sb.WriteString("| Old repo | Old # | Title | New radgo # |\n|---|---|---|---|\n")
	for _, r := range rows {
		t := strings.ReplaceAll(strings.ReplaceAll(r.title, "|", "\\|"), "\n", " ")
		extra := ""
		if *dry && !r.skip {
			extra = " (predicted, dry run)"
		}
		sb.WriteString(fmt.Sprintf("| %s | %d | %s | #%d%s |\n", r.repo, r.oldNum, t, r.newNum, extra))
	}
	if err := os.WriteFile(*out, []byte(sb.String()), 0o644); err != nil {
		fatalf("write %s: %v", *out, err)
	}

	// 6. Report.
	mode := "DRY RUN (GET requests only)"
	if !*dry {
		mode = "REAL RUN"
	}
	fmt.Printf("Mode: %s\n", mode)
	fmt.Printf("radgo today: %d issues/PRs, %d labels, %d milestones, %d assignable users\n", rgCount, len(rgLabels), len(rgMilestones), len(rgAssignees))
	for _, r := range oldRepos {
		fmt.Printf("%s: %d open issues read, %d to create, %d comments to copy, %d labels, %d milestones\n",
			r, len(old[r].issues), issueCount[r], commentCount[r], len(old[r].labels), len(old[r].milestones))
	}
	fmt.Printf("Labels to create: %d of %d wanted\n", len(labelsToCreate), len(wanted))
	for _, l := range labelsToCreate {
		fmt.Printf("  + %s\n", l.Name)
	}
	fmt.Printf("Milestones to create: %d\n", len(msToCreate))
	for _, r := range oldRepos {
		cnt := map[string]int{}
		for _, is := range old[r].issues {
			if is.Milestone != nil {
				cnt[is.Milestone.Title]++
			}
		}
		var ks []string
		for k := range cnt {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			dest := milestoneMap[k]
			if k == desktopMilestone {
				dest = "(none, label desktop)"
			} else if dest == "" {
				dest = "(none, not mapped)"
			}
			fmt.Printf("  %s open issues in milestone %q -> %s: %d\n", r, k, dest, cnt[k])
		}
	}
	if len(unmapped) == 0 {
		fmt.Println("Milestones not mapped that have open issues: none")
	} else {
		for k, v := range unmapped {
			fmt.Printf("Milestone not mapped, has open issues: %s (%d)\n", k, v)
		}
	}
	if len(missingAssignees) == 0 {
		fmt.Println("Assignees not found on radgo: none")
	} else {
		for _, n := range assigneeNotes {
			fmt.Println("Assignee note: " + n)
		}
	}
	for _, n := range notes {
		fmt.Println("Label note: " + n)
	}
	skipped := 0
	for _, r := range rows {
		if r.skip {
			skipped++
		}
	}
	fmt.Printf("Issues already moved (skipped): %d\n", skipped)
	if *dry {
		fmt.Printf("API calls: %d GET so far (all reads); a real run would make %d more write calls (%d labels, %d milestones, %d issues, %d comments), about %d in total\n",
			reads, writes, len(labelsToCreate), len(msToCreate), issueCount["radlib-go"]+issueCount["radui-go"], commentCount["radlib-go"]+commentCount["radui-go"], reads+writes)
	} else {
		fmt.Printf("API calls made: %d GET, %d write\n", reads, writes)
	}
	fmt.Printf("Issue map written to %s\n", *out)
}
