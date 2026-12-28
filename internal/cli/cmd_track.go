package cli

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
)

// trackCommands: what an agent is pushing forward (推进中的事), shown above
// its chat in the App. The agent keeps it up to date; people read it and
// give their OK there.
func trackCommands() *Command {
	id := Flag{Name: "id", Kind: String, Required: true, Help: "Track id (trk_...)"}
	step := Flag{Name: "step", Kind: String, Help: "Which step: its number (1 is the first) or id; default the one in hand (say which when several go on at once)"}
	note := Flag{Name: "note", Kind: String, Help: "A short word on it, shown under the step (500 characters at most)"}
	link := Flag{Name: "link", Kind: String, Help: "What to look at: a web address, or the id of a message with the files (msg_...)"}
	adminFile := Flag{Name: "admin-token-file", Kind: String, Help: "File containing the owner's/admin token (people; agents use their own)"}

	const stepSyntax = `A step is its title, then who does it: "Write the copy", "Build the page @web-codex",
"Sign off the design @console:ann". Without anyone it is yours. An agent goes by its name or
alias, a person by their sender (@console:ann; @owner is your owner). A person's step needs their
OK: when it is its turn the App notifies them and offers "Approve" and "Ask for changes" there,
and their answer reaches you as a task, so do not also ask the same with myco message ask.
A step that starts with "+ " goes on at the same time as the one before it: "Build the API @api",
"+ Build the page @web", "+ Write the copy". They are in hand together, each is ticked on its own
(done --step 3), and what follows begins when all of them are finished.`

	change := func(name, summary, long string, examples []string, flags []Flag, fill func(e *env, in *api.TrackUpdate) error) *Command {
		return &Command{Name: name, Summary: summary, Long: long, Examples: examples, Mutating: true, Flags: append([]Flag{id}, flags...),
			Run: handler(func(e *env) error {
				if err := e.in.Require("id"); err != nil {
					return err
				}
				in := api.TrackUpdate{Action: name, Step: e.in.String("step")}
				in.Note, in.Link = trackSet(e, "note"), trackSet(e, "link")
				if fill != nil {
					if err := fill(e, &in); err != nil {
						return err
					}
				}
				c, err := e.agentClient()
				if err != nil {
					return err
				}
				t, err := c.ChangeTrack(e.in.Ctx, e.in.String("id"), in, e.in.Bool("dry-run"))
				return trackPrint(e, t, err)
			})}
	}

	start := &Command{
		Name: "start", Summary: "Start showing something you push forward: its title and the steps you know now", Mutating: true,
		Long: `The App shows it above your chat until it is done: each step ticked, the one in hand, and who it
waits for. Use one per thing with several steps or hand-offs that outlives a single task. Give the
steps you know now; add, skip or go back to steps as things turn out.

` + stepSyntax,
		Examples: []string{
			`myco track start --title "Launch the new site" --step "Write the copy" --step "Build the page @web-codex" --step "Sign off the page @console:ann" --step "Go live"`,
			`myco track start --title "New sign-up" --step "Agree on the API" --step "Build the API @api" --step "+ Build the page @web" --step "+ Write the copy" --step "Try it all together"`,
		},
		Flags: []Flag{
			{Name: "title", Kind: String, Required: true, Help: "What you are pushing forward (80 characters at most)"},
			{Name: "step", Kind: List, NoSplit: true, Required: true, Help: `A step, optionally with who does it: "Sign off the page @console:ann"; repeatable, in order (30 at most); "+ Write the copy" goes on at the same time as the one before`},
			{Name: "project", Kind: String, Env: "MYCO_PROJECT", Help: "The project it is for (default: the current task's); its members see it too"},
		},
		Run: handler(func(e *env) error {
			if err := e.in.Require("title", "step"); err != nil {
				return err
			}
			c, err := e.agentClient()
			if err != nil {
				return err
			}
			t, err := c.StartTrack(e.in.Ctx, api.TrackCreate{Title: e.in.String("title"), Project: e.in.String("project"), Steps: trackSteps(e.in.List("step"))}, e.in.Bool("dry-run"))
			return trackPrint(e, t, err)
		}),
	}
	done := change("done", "Tick the step in hand; the next one is then in hand",
		"With --next-note and --next-link the next step says at once what there is to look at: give them\nwhen a person's OK comes next. Of steps that go on at the same time, say which one is done with\n--step; the next one begins when all of them are.",
		[]string{
			`myco track done --id trk_abc --note "3 pages, zh and en"`,
			`myco track done --id trk_abc --step 3`,
			`myco track done --id trk_abc --next-note "Version 3: new hero picture" --next-link https://example.com/preview`,
		},
		[]Flag{step, note, link, {Name: "next-note", Kind: String, Help: "Note for the step that follows"}, {Name: "next-link", Kind: String, Help: "Link for the step that follows"}},
		func(e *env, in *api.TrackUpdate) error {
			in.NextNote, in.NextLink = e.in.String("next-note"), e.in.String("next-link")
			return nil
		})
	noteCmd := change("note", "Say how the step in hand stands, without ticking it", "",
		[]string{`myco track note --id trk_abc --note "3 of 7 endpoints"`}, []Flag{step, note, link}, nil)
	ask := change("ask", "Put the step in hand to its person: what to look at, or a new version after they wanted changes",
		"A person's step waits for them by itself once it is its turn. After they asked for changes it is\nyours again: make them, then ask once more.",
		[]string{`myco track ask --id trk_abc --note "Version 4: darker button" --link msg_abc123`}, []Flag{{Name: "step", Kind: String, Help: "Which one, when several people are asked at once: its number or id"}, note, link}, nil)
	add := change("add", "Add steps, at the end or after one (reopens a finished track)", stepSyntax,
		[]string{`myco track add --id trk_abc --step "Another round of tests" --after 3`, `myco track add --id trk_abc --step "+ Write the copy @docs" --after 2`},
		[]Flag{{Name: "step", Kind: List, NoSplit: true, Required: true, Help: `A step, as in myco track start; repeatable`},
			{Name: "after", Kind: String, Help: "Put them after this step (its number or id) and those that go on together with it; default the end"}},
		func(e *env, in *api.TrackUpdate) error {
			if err := e.in.Require("step"); err != nil {
				return err
			}
			in.Step, in.Steps = e.in.String("after"), trackSteps(e.in.List("step"))
			return nil
		})
	set := change("set", "Change a track's title, or a step's title, who does it, or whether it goes on together with the one before", "",
		[]string{`myco track set --id trk_abc --title "Launch the new site (phase 1)"`, `myco track set --id trk_abc --step 3 --who @console:bo`, `myco track set --id trk_abc --step 3 --together`},
		[]Flag{{Name: "title", Kind: String, Help: "The track's new title"}, step,
			{Name: "step-title", Kind: String, Help: "The step's new title"},
			{Name: "who", Kind: String, Help: "Who does the step now (@console:ann, @web-codex, @owner; @me for you)"},
			{Name: "together", Kind: Bool, Help: "It goes on at the same time as the step before it (--no-together: after it)"}, note, link},
		func(e *env, in *api.TrackUpdate) error {
			in.Title, in.StepTitle, in.Who = trackSet(e, "title"), trackSet(e, "step-title"), trackSet(e, "who")
			if in.Who != nil {
				w := trackWho(*in.Who)
				in.Who = &w
			}
			if e.in.IsSet("together") {
				b := e.in.Bool("together")
				in.Together = &b
			}
			return nil
		})
	skip := change("skip", "Skip a step that is not needed after all", "",
		[]string{`myco track skip --id trk_abc --step 4 --note "No migration needed"`}, []Flag{step, note}, nil)
	back := change("back", "Go back to an earlier step: it and those after it are to do again", "Steps that go on at the same time as it stand as they are.",
		[]string{`myco track back --id trk_abc --step 2 --note "The page breaks on phones"`},
		[]Flag{{Name: "step", Kind: String, Required: true, Help: "The step to go back to: its number or id"}, note}, nil)
	closeCmd := change("close", "End a track with steps left: the rest is not needed, or it does not go on (--dropped)",
		"A track whose steps are all ticked ends by itself.",
		[]string{`myco track close --id trk_abc --dropped --note "Postponed to next quarter"`},
		[]Flag{{Name: "dropped", Kind: Bool, Help: "It does not go on (default: the rest is not needed, it is done)"}, note},
		func(e *env, in *api.TrackUpdate) error { in.Dropped = e.in.Bool("dropped"); return nil })

	list := &Command{
		Name: "list", Summary: "List what is being pushed forward: yours and what you may see",
		Examples: []string{"myco track list --mine", "myco track list --project website --all"},
		Flags: []Flag{{Name: "mine", Kind: Bool, Help: "Only your own (agents)"}, {Name: "agent", Kind: String, Help: "Only this agent's"},
			{Name: "project", Kind: String, Help: "Only this project's"}, {Name: "all", Kind: Bool, Help: "Ended ones too"}, adminFile},
		Run: handler(func(e *env) error {
			c, err := e.watchClient()
			if err != nil {
				return err
			}
			agent := e.in.String("agent")
			if e.in.Bool("mine") {
				me, err := c.Me(e.in.Ctx)
				if err != nil {
					return err
				}
				agent = me.Name
			}
			state := ""
			if e.in.Bool("all") {
				state = "all"
			}
			ts, err := c.Tracks(e.in.Ctx, agent, e.in.String("project"), state)
			if err != nil {
				return trackErr(err)
			}
			if ts == nil {
				ts = []*api.Track{}
			}
			return e.p.Print(api.TrackList{Tracks: ts}, func(w io.Writer) {
				if len(ts) == 0 {
					fmt.Fprintln(w, "nothing")
				}
				for i, t := range ts {
					if i > 0 {
						fmt.Fprintln(w)
					}
					trackText(w, t)
				}
			})
		}),
	}
	show := &Command{
		Name: "show", Summary: "Show one with its steps", Examples: []string{"myco track show --id trk_abc"}, Flags: []Flag{id, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("id"); err != nil {
				return err
			}
			c, err := e.watchClient()
			if err != nil {
				return err
			}
			t, err := c.Track(e.in.Ctx, e.in.String("id"))
			return trackPrint(e, t, err)
		}),
	}
	return (&Command{Name: "track", Summary: "Show what you push forward above your chat: its steps, ticked as they get done, and who it waits for"}).
		Add(start, done, noteCmd, ask, add, set, skip, back, closeCmd, list, show)
}

// trackSet is a flag's value when it was given ("" clears).
func trackSet(e *env, name string) *string {
	if !e.in.IsSet(name) {
		return nil
	}
	v := e.in.String(name)
	return &v
}

var stepWho = regexp.MustCompile(`^(.*\S)\s+@(\S+)$`)

// trackSteps reads "title @who", with "+ " before it when it goes on at the
// same time as the one before; an @ with a space after it, or inside a word,
// belongs to the title.
func trackSteps(in []string) []api.TrackStepInput {
	out := make([]api.TrackStepInput, 0, len(in))
	for _, v := range in {
		v, together := strings.CutPrefix(strings.TrimSpace(v), "+ ")
		v = strings.TrimSpace(v)
		if m := stepWho.FindStringSubmatch(v); m != nil {
			out = append(out, api.TrackStepInput{Title: m[1], Who: trackWho(m[2]), Together: together})
			continue
		}
		out = append(out, api.TrackStepInput{Title: v, Together: together})
	}
	return out
}

// trackWho: "@web-codex" is the agent web-codex, "@console:ann" the person's
// sender, which keeps its @.
func trackWho(v string) string {
	v = strings.TrimPrefix(strings.TrimSpace(v), "@")
	if strings.HasPrefix(v, "console:") {
		return "@" + v
	}
	return v
}

func trackPrint(e *env, t *api.Track, err error) error {
	if err != nil {
		return trackErr(err)
	}
	if e.in.Bool("dry-run") {
		return e.dryRun(t)
	}
	return e.p.Print(t, func(w io.Writer) { trackText(w, t) })
}

func trackText(w io.Writer, t *api.Track) {
	fmt.Fprintf(w, "%s  %s  [%s]", t.ID, t.Title, t.State)
	if t.Project != "" {
		fmt.Fprintf(w, "  project %s", t.Project)
	}
	fmt.Fprintf(w, "  %s\n", t.Agent)
	waiting := t.Waiting()
	for i := range t.Steps {
		s := &t.Steps[i]
		mark := map[string]string{"done": "x", "doing": "~", "skipped": "-"}[s.State]
		if mark == "" {
			mark = " "
		}
		plus := ""
		if s.Together {
			plus = "+ "
		}
		fmt.Fprintf(w, "  %2d. [%s] %s%s", i+1, mark, plus, s.Title)
		if s.Who != "" {
			fmt.Fprintf(w, "  (%s)", s.Who)
		}
		if s.Note != "" {
			fmt.Fprintf(w, "  %s", strings.Join(strings.Fields(s.Note), " "))
		}
		if s.State == "doing" {
			switch {
			case s.Returned != nil:
				fmt.Fprintf(w, "  <- %s wants changes: %s", s.Returned.By, strings.Join(strings.Fields(s.Returned.Note), " "))
			case slices.Contains(waiting, s):
				fmt.Fprintf(w, "  <- waits for %s", s.Who)
			}
		}
		fmt.Fprintln(w)
	}
	if t.Outcome != "" {
		fmt.Fprintf(w, "  %s\n", t.Outcome)
	}
}

// trackErr says what to do on a hub without tracks.
func trackErr(err error) error {
	if e, ok := client.AsError(err); ok && e.Status == 404 && (e.Code == "" || e.Code == "internal" || strings.Contains(e.Message, "not enabled")) {
		return errorf("not_supported", ExitNotFound, "the hub needs a newer myco (sudo myco upgrade on the server); until then, send your steps as a checklist with myco message progress", "this hub has no tracks yet")
	}
	if e, ok := client.AsError(err); ok && e.Status == 400 && strings.Contains(e.Message, `unknown field "together"`) {
		return errorf("not_supported", ExitNotFound, "the hub needs a newer myco (sudo myco upgrade on the server); until then, give the steps one after the other, without \"+ \" or --together", "this hub's tracks have no steps that go on at the same time yet")
	}
	return err
}
