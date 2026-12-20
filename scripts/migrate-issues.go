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

// call performs one API request. It refuses any write outside radon/radgo.
func call(method, path string, body, out any) {
	if method != http.MethodGet && !strings.HasPrefix(path, "/repos/"+owner+"/"+target+"/") {
		fatalf("refusing %s %s: writes are only allowed on %s/%s", method, path, owner, target)
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			fatalf("marshal: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	for attempt := 0; ; attempt++ {
		if rdr != nil {
			rdr.(*bytes.Reader).Seek(0, io.SeekStart)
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
			if resp.StatusCode == 429 || resp.StatusCode >= 500 {
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			} else if resp.StatusCode >= 300 {
				fatalf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, truncate(string(data), 300))
			} else {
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
		}
		if attempt >= 3 {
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

	// 2. Labels.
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
	var labelsToCreate []label
	for _, w := range wanted {
		if _, ok := labelID[w.Name]; !ok {
			labelsToCreate = append(labelsToCreate, w.label)
		}
	}
	for _, l := range labelsToCreate {
		if !*dry {
			var created label
			call("POST", repoPath(target)+"/labels", map[string]string{
				"name": l.Name, "color": normColor(l.Color), "description": l.Description}, &created)
			labelID[l.Name] = created.ID
		} else {
			writes++ // counted as a planned call in dry-run
		}
	}

	// 3. Milestones.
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
			msWanted = append(msWanted, msWant{nt, m.Description, m.DueOn})
		}
	}
	msToCreate := 0
	for _, w := range msWanted {
		if _, ok := msID[w.title]; ok {
			continue
		}
		msToCreate++
		if !*dry {
			var created milestone
			body := map[string]any{"title": w.title, "description": w.desc}
			if w.due != nil {
				body["due_on"] = *w.due
			}
			call("POST", repoPath(target)+"/milestones", body, &created)
			msID[w.title] = created.ID
		} else {
			writes++
		}
	}

	// Existing moved issues, by marker.
	existing := map[string]int{} // marker -> radgo number
	next := 1
	for _, is := range rgIssues {
		if is.Number >= next {
			next = is.Number + 1
		}
		for _, line := range strings.Split(is.Body, "\n") {
			if strings.HasPrefix(line, "Moved from radon/") {
				if i := strings.Index(line, " ("); i > 0 {
					existing[line[:i]] = is.Number
				}
			}
		}
	}
	rgCount := len(rgIssues)

	// 4. Issues.
	type row struct {
		repo   string
		oldNum int
		title  string
		newNum int
		skip   bool
	}
	var rows []row
	commentCount := map[string]int{}
	issueCount := map[string]int{}
	missingAssignees := map[string]bool{}
	var assigneeNotes []string
	for _, r := range oldRepos {
		for _, is := range old[r].issues {
			marker := fmt.Sprintf("Moved from %s/%s#%d", owner, r, is.Number)
			if n, ok := existing[marker]; ok {
				rows = append(rows, row{r, is.Number, is.Title, n, true})
				continue
			}
			num := next
			next++
			issueCount[r]++
			cs := old[r].comments[is.Number]
			commentCount[r] += len(cs)
			rows = append(rows, row{r, is.Number, is.Title, num, false})

			var names []string
			for _, l := range is.Labels {
				names = append(names, l.Name)
			}
			names = append(names, repoTag[r])
			ms := ""
			if is.Milestone != nil {
				if is.Milestone.Title == desktopMilestone {
					names = append(names, "desktop")
				} else if nt, ok := milestoneMap[is.Milestone.Title]; ok {
					ms = nt
				}
			}
			var ids []int64
			for _, n := range names {
				if id, ok := labelID[n]; ok {
					ids = append(ids, id)
				} else if !*dry {
					fatalf("label %q has no id", n)
				}
			}
			var assignees []string
			for _, a := range is.Assignees {
				if assignable[strings.ToLower(a.Login)] {
					assignees = append(assignees, a.Login)
				} else {
					missingAssignees[a.Login] = true
					assigneeNotes = append(assigneeNotes, fmt.Sprintf("%s#%d: assignee %s not found on radgo", r, is.Number, a.Login))
				}
			}
			footer := fmt.Sprintf("%s (opened %s by %s).", marker, ctDate(is.CreatedAt), login(is.User))
			body := strings.TrimRight(is.Body, "\n ")
			if body != "" {
				body += "\n\n"
			}
			body += "---\n\n" + footer

			if *dry {
				writes += 1 + len(cs)
				continue
			}
			req := map[string]any{"title": is.Title, "body": body, "labels": ids}
			if len(assignees) > 0 {
				req["assignees"] = assignees
			}
			if ms != "" {
				req["milestone"] = msID[ms]
			}
			var created issue
			call("POST", repoPath(target)+"/issues", req, &created)
			if created.Number != num {
				fmt.Printf("note: %s#%d became radgo#%d (predicted %d)\n", r, is.Number, created.Number, num)
				rows[len(rows)-1].newNum = created.Number
				next = created.Number + 1
			}
			for _, c := range cs {
				cb := fmt.Sprintf("**%s**, %s:\n\n%s", login(c.User), ctTime(c.CreatedAt), c.Body)
				call("POST", fmt.Sprintf("%s/issues/%d/comments", repoPath(target), created.Number), map[string]string{"body": cb}, nil)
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
	fmt.Printf("Milestones to create: %d\n", msToCreate)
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
			reads, writes, len(labelsToCreate), msToCreate, issueCount["radlib-go"]+issueCount["radui-go"], commentCount["radlib-go"]+commentCount["radui-go"], reads+writes)
	} else {
		fmt.Printf("API calls made: %d GET, %d write\n", reads, writes)
	}
	fmt.Printf("Issue map written to %s\n", *out)
}
