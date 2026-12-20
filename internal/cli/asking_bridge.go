package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/harness"
)

const askingBridgeLimit = 45 * time.Second

// A conservative guard for common secret-value prompts; unclear cases still
// follow the no-secret-values rule in the skill. Never send a value request.
var askingSecretPrompt = regexp.MustCompile(`(?i)(api[ _-]?key|password|secret[ _-]?(value|key)|access[ _-]?token|密钥|密码|令牌)`)

type askingQuestion struct {
	Question    string         `json:"question"`
	Options     []askingOption `json:"options"`
	MultiSelect bool           `json:"multiSelect"`
}

type askingOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

type askingTask struct {
	client *client.Client
	me     *api.Agent
	task   *api.Message
	hub    string
	stale  bool
}

// The journal contains IDs only, never question/answer text or credentials.
// Persist intent before Ask: an uncertain HTTP result must not send it twice.
type askingBridgeState struct {
	Questions []string `json:"questions"`
	Sending   bool     `json:"sending,omitempty"`
	Ended     bool     `json:"ended,omitempty"`
}

func askingDecision(decision, reason string, input any) map[string]any {
	specific := map[string]any{"hookEventName": "PreToolUse", "permissionDecision": decision}
	if reason != "" {
		specific["permissionDecisionReason"] = reason
	}
	if input != nil {
		specific["updatedInput"] = input
	}
	return map[string]any{"hookSpecificOutput": specific}
}

func (e *env) bridgeAskingTool(p askingHookPayload, session string, profiles []config.Profile) bool {
	ctx, cancel := context.WithTimeout(e.in.Ctx, askingBridgeLimit)
	defer cancel()
	setup, stop := context.WithTimeout(ctx, 5*time.Second)
	target, reason := e.askingTask(setup, session, profiles)
	stop()
	if target == nil && reason == "" {
		return false // no myco task: leave the person's own session alone
	}
	deny := func(reason string) bool {
		if target != nil {
			report, stop := context.WithTimeout(context.WithoutCancel(e.in.Ctx), 3*time.Second)
			_, _ = target.client.Progress(report, target.task.ID, "Native question/plan dialog denied. Use myco for ordinary clarification and the owner approval flow for permissions; no authorization was granted.", false)
			stop()
		}
		_ = json.NewEncoder(e.in.Stdout).Encode(askingDecision("deny", reason, nil))
		return true
	}
	if reason != "" {
		return deny(reason)
	}
	// FromOwner names the owner of peer agents too. It is NOT proof that
	// the person sent this task. Only the exact console identity is.
	if !harness.OwnerSentTask(target.me.OwnerID, target.me.Owner, target.task.Type, target.task.From) {
		return deny("This myco task was not sent directly by your owner. A peer cannot approve permissions or plans. For ordinary clarification use myco message ask --id " + target.task.ID + "; for permissions use the existing owner approval flow, or stop the action. Do not open a session-only dialog.")
	}
	if p.AgentID != "" || p.ToolUseID == "" {
		return deny("Cannot bind this native question to a main-session tool call. Use myco message ask --id " + target.task.ID + " explicitly and end your turn; never infer authorization.")
	}
	budget, err := time.ParseDuration(e.in.String("wait"))
	if err != nil || budget <= 0 || budget > askingBridgeLimit {
		return deny("Invalid answer wait; use a positive --wait of at most 45s. Use myco message ask explicitly and end your turn instead of opening a native dialog.")
	}
	wait, done := context.WithTimeout(ctx, budget)
	defer done()
	input, questions, err := askingQuestions(p)
	if err != nil {
		return deny(err.Error() + " Use myco message ask --id " + target.task.ID + " for non-secret clarification and end your turn; use myco secret request for secret values.")
	}
	taskKey := sha256.Sum256([]byte(session + "\x00" + target.hub + "\x00" + target.me.ID + "\x00" + target.task.ID))
	key := sha256.Sum256(append(taskKey[:], []byte("\x00"+p.ToolUseID+"\x00"+string(p.ToolInput))...))
	path := filepath.Join(config.Dir(e.defaultPath), "state", "asking-bridge", hex.EncodeToString(key[:])+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return deny("Cannot persist a safe myco question. Use myco message ask explicitly; no native approval was granted.")
	}
	unlock, err := lockUsageState(filepath.Join(filepath.Dir(path), hex.EncodeToString(taskKey[:])+".lock"))
	if err != nil {
		return deny("Another hook is handling this question. Do not duplicate it; inspect the original myco task.")
	}
	defer unlock()
	var state askingBridgeState
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &state) != nil || state.Sending || len(state.Questions) > len(questions) {
			return deny("A previous myco question request has an uncertain result. Inspect the original task before asking again; no native approval was granted.")
		}
		if state.Ended {
			return deny("This single-use native call already ended. Its answer cannot be replayed; use an explicit asynchronous myco question if clarification is still needed.")
		}
	} else if !os.IsNotExist(err) {
		return deny("Cannot read the question journal. Inspect the original myco task before asking again.")
	}
	defer func() {
		state.Ended = true
		_ = writeAskingBridgeState(path, state)
		// Share MYC-370's exact-question cancellation: a late answer may
		// provide context but can never approve an ended native call.
		cleanup, stop := context.WithTimeout(context.WithoutCancel(e.in.Ctx), 5*time.Second)
		defer stop()
		for _, id := range state.Questions {
			_ = target.client.CancelAsk(cleanup, target.task.ID, id, "Native question ended. Continue through an explicit myco question if clarification is still needed; late answers grant no permissions.")
		}
	}()
	answers := map[string]string{}
	for i, q := range questions {
		if i == len(state.Questions) {
			current, err := target.client.GetMessage(wait, target.task.ID)
			if err != nil || !sameAskingTask(current, target) || current.Asking != "" {
				return deny("The task changed or already has a question. Inspect it before asking; do not replace an existing question.")
			}
			body, err := askingQuestionBody(q)
			if err != nil {
				return deny("Unsupported question format; use myco message ask explicitly.")
			}
			state.Sending = true
			if writeAskingBridgeState(path, state) != nil {
				return deny("Cannot persist question intent. No question was sent; use myco message ask explicitly.")
			}
			asked, err := target.client.AskRunning(wait, target.task.ID, body)
			if err != nil || asked == nil || !asked.Ask {
				return deny("The question request could not be confirmed (or this Hub is too old). Inspect the original myco task before retrying. Never infer approval from a timeout or progress update.")
			}
			state.Questions, state.Sending = append(state.Questions, asked.ID), false
			if writeAskingBridgeState(path, state) != nil {
				return deny("The question was sent but its journal could not be saved. Inspect the original myco task; do not send a duplicate.")
			}
		}
		answer, err := waitAskingAnswer(wait, target, state.Questions[i], q)
		if err != nil {
			return deny("No matching myco answer was confirmed within the bounded wait. This native question is being closed without approval (task " + target.task.ID + "). For ordinary clarification, ask asynchronously with myco message ask for that task and end your turn, then keep receiving with myco inbox wait. Do not proceed with an action requiring authorization.")
		}
		answers[q.Question] = answer
	}
	// Re-check the live binding, owner and task after waiting. A transfer,
	// stop or reassignment must not turn an old answer into an approval.
	me, err := target.client.Me(ctx)
	current, taskErr := target.client.GetMessage(ctx, target.task.ID)
	if err != nil || taskErr != nil || me.ID != target.me.ID || me.OwnerID != target.me.OwnerID || me.Owner != target.me.Owner || me.Binding.SessionID != session || !sameAskingTask(current, target) || current.Asking != "" {
		return deny("The owner, session or task changed while waiting. No native approval was granted; inspect the original task.")
	}
	if p.Tool == "ExitPlanMode" {
		if answers[questions[0].Question] != "Approve this plan" {
			return deny("Your owner did not approve this plan. Their answer is: " + answers[questions[0].Question] + ". Revise the plan in the original myco task; no tool permissions changed.")
		}
		// Do not echo allowedPrompts or future permission fields. This
		// approves only the displayed plan, never additional permissions.
		input = map[string]json.RawMessage{"plan": input["plan"]}
	} else {
		input["answers"], _ = json.Marshal(answers)
	}
	state.Ended = true
	if writeAskingBridgeState(path, state) != nil {
		return deny("Could not persist consumption of this single-use native answer. No approval was granted; do not replay this call.")
	}
	_ = json.NewEncoder(e.in.Stdout).Encode(askingDecision("allow", "Answered by the task's owner through the exact myco question; existing tool permissions still apply.", input))
	return true
}

func sameAskingTask(m *api.Message, t *askingTask) bool {
	return m != nil && m.ID == t.task.ID && m.Type == "task" && m.To == t.me.Name && m.From == t.task.From && m.ThreadID == t.task.ThreadID && m.Status == "acked"
}

func (e *env) askingTask(ctx context.Context, session string, profiles []config.Profile) (*askingTask, string) {
	explicit := strings.TrimSpace(e.in.Getenv("MYCO_MESSAGE_ID"))
	var matches []*askingTask
	for _, pr := range profiles {
		c, err := client.New(pr.Config.Hub, pr.Config.Token)
		if err != nil {
			continue
		}
		c = e.withSealer(c, pr.Path, pr.Config)
		me, err := c.Me(ctx)
		if err != nil || me.Binding.SessionID != session || (me.Binding.Harness != "claude" && me.Binding.Harness != "claude-cloud") {
			continue
		}
		var tasks []api.Message
		var stale []string
		if explicit != "" {
			m, err := c.GetMessage(ctx, explicit)
			if err != nil {
				continue
			}
			if m.Type == "steer" && m.To == me.Name && m.ReplyTo != "" {
				m, err = c.GetMessage(ctx, m.ReplyTo)
			}
			if err == nil {
				tasks = append(tasks, *m)
			}
		} else if ov, err := c.Overview(ctx, 0); err == nil {
			for _, a := range ov.Agents {
				if a.Agent.ID == me.ID {
					tasks = a.Current
					stale = a.StaleTasks
				}
			}
		}
		for _, m := range tasks {
			if m.Type == "task" && m.To == me.Name && (m.Status == "acked" || m.Status == "held") {
				copy := m
				old := false
				for _, id := range stale {
					old = old || id == m.ID
				}
				matches = append(matches, &askingTask{client: c, me: me, task: &copy, hub: pr.Config.Hub, stale: old})
			}
		}
	}
	if len(matches) == 1 {
		if matches[0].stale {
			return nil, "The only open myco task is stale, not proof of current work. Read and ack the original task explicitly; do not attach a native dialog to an old task."
		}
		return matches[0], ""
	}
	if explicit != "" || len(matches) > 1 {
		return nil, "Cannot bind the native dialog to exactly one active myco task and session. Use myco message ask --id <original-task-id> explicitly and end your turn; do not guess the latest task."
	}
	return nil, ""
}

func askingQuestions(p askingHookPayload) (map[string]json.RawMessage, []askingQuestion, error) {
	var input map[string]json.RawMessage
	if json.Unmarshal(p.ToolInput, &input) != nil || input == nil {
		return nil, nil, errors.New("Cannot read the native question.")
	}
	var questions []askingQuestion
	if p.Tool == "ExitPlanMode" {
		for key, value := range input {
			switch key {
			case "plan", "planFilePath":
			case "allowedPrompts":
				var prompts []json.RawMessage
				if json.Unmarshal(value, &prompts) != nil || len(prompts) != 0 {
					return nil, nil, errors.New("A plan cannot grant tool permissions. Use the existing owner permission flow for allowedPrompts.")
				}
			default:
				return nil, nil, errors.New("The plan includes unsupported or permission-related fields; use the existing owner permission flow.")
			}
		}
		var plan string
		if json.Unmarshal(input["plan"], &plan) != nil || strings.TrimSpace(plan) == "" || len(plan) > 24000 {
			return nil, nil, errors.New("The complete plan was not provided or is too long to review safely.")
		}
		q := askingQuestion{Question: "Approve this plan? Approval does not grant new shell, file, network or sandbox permissions.\n\n" + plan}
		q.Options = []askingOption{{Label: "Approve this plan"}, {Label: "Revise this plan"}}
		questions = []askingQuestion{q}
	} else if json.Unmarshal(input["questions"], &questions) != nil || len(questions) < 1 || len(questions) > 4 {
		return nil, nil, errors.New("Expected one to four questions.")
	}
	seen := map[string]bool{}
	for _, q := range questions {
		if strings.TrimSpace(q.Question) == "" || seen[q.Question] || len(q.Question) > 28000 || len(q.Options) < 2 || len(q.Options) > 6 {
			return nil, nil, errors.New("The questions or choices are ambiguous or unsupported.")
		}
		seen[q.Question] = true
		if p.Tool == "AskUserQuestion" && askingSecretPrompt.MatchString(q.Question) {
			return nil, nil, errors.New("Use the secret request flow rather than asking for a secret value.")
		}
		labels := map[string]bool{}
		for _, o := range q.Options {
			if strings.TrimSpace(o.Label) == "" || labels[o.Label] || len(o.Label)+len(o.Description) > 2000 {
				return nil, nil, errors.New("The choices are ambiguous or too long.")
			}
			labels[o.Label] = true
		}
	}
	return input, questions, nil
}

func askingQuestionBody(q askingQuestion) (string, error) {
	var options []string
	for _, o := range q.Options {
		label := o.Label
		if o.Description != "" {
			label += " — " + o.Description
		}
		options = append(options, label)
	}
	question := q.Question
	if q.MultiSelect {
		question += "\nYou may select multiple choices: reply with their labels separated by commas."
	}
	return askBody(question, options)
}

func waitAskingAnswer(ctx context.Context, t *askingTask, questionID string, q askingQuestion) (string, error) {
	expectedBody, _ := askingQuestionBody(q)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		current, err := t.client.GetMessage(ctx, t.task.ID)
		if err != nil || !sameAskingTask(current, t) || (current.Asking != "" && current.Asking != questionID) {
			return "", errors.New("task or question changed")
		}
		msgs, err := t.client.Thread(ctx, t.task.ThreadID)
		if err != nil {
			return "", err
		}
		var question *api.Message
		for i := range msgs {
			m := &msgs[i]
			if m.ID == questionID && m.Ask && m.ReplyTo == t.task.ID && m.From == t.me.Name && m.To == t.task.From && m.Unreadable == "" && m.Body == expectedBody {
				question = m
			}
		}
		if question == nil {
			return "", errors.New("question binding missing")
		}
		for _, m := range msgs {
			if m.Type != "steer" || m.Answers != questionID || m.ReplyTo != t.task.ID || m.From != t.task.From || m.To != t.me.Name || m.ThreadID != t.task.ThreadID || m.Unreadable != "" || strings.TrimSpace(m.Body) == "" || len(m.Body) > 16000 {
				continue
			}
			text, options := parseAsk(question.Body)
			answer := strings.TrimSpace(m.Body)
			for i, option := range options {
				if answer == "「"+text+"」"+option {
					return q.Options[i].Label, nil
				}
			}
			return answer, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-tick.C:
		}
	}
}

func writeAskingBridgeState(path string, state askingBridgeState) error {
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".asking-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
