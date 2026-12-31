package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"hikari/internal/api"
	"hikari/internal/ask"
	"hikari/internal/config"
)

const askUsage = `usage: hikari --ask VERB
  mcp                the Ryoni tool server, JSON-RPC lines on stdin and stdout
  context            what the open window shows, for Oni Helper's key
  call NAME [JSON]   one tool call [--game STORE/ID] [--page PAGE] [--json]
  show ID            the whole plan as JSON
  apply ID           do a planned job
  drop ID            forget a planned job
  undo ID            put an applied job back
  open TARGET        navigate Hikari to a game, mod page, or section`

const askApplyTimeout = 10 * time.Minute

// runAsk executes `hikari --ask VERB` (or `hikari ask VERB`) and returns the
// process exit code. It follows the exact Ryofiles / Oni Helper CLI contract.
func runAsk(args []string, in io.Reader, out, errs io.Writer) int {
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	socket := ""
	cleaned := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--socket" && i+1 < len(args) {
			socket = args[i+1]
			i++
			continue
		}
		if s, ok := strings.CutPrefix(args[i], "--socket="); ok {
			socket = s
			continue
		}
		cleaned = append(cleaned, args[i])
	}
	args = cleaned

	usageOut := func() int {
		fmt.Fprintln(errs, askUsage)
		return 2
	}
	if len(args) == 0 {
		return usageOut()
	}
	verb, rest := args[0], args[1:]
	if socket == "" {
		socket = config.SocketPath()
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)

	switch {
	case verb == "mcp" && len(rest) == 0:
		stop()
		h := &daemonMCPHandler{socket: socket}
		if err := ask.ServeMCP(context.Background(), in, out, h); err != nil {
			fmt.Fprintln(errs, err)
			return 1
		}
		return 0

	case verb == "context" && len(rest) == 0:
		client, err := api.Dial(socket)
		if err != nil {
			fmt.Fprintln(errs, "Hikari is not running")
			return 1
		}
		defer client.Close()
		var askCtx ask.AskContext
		if err := client.CallTimeout("ask.context.get", map[string]any{}, &askCtx, 3*time.Second); err != nil {
			fmt.Fprintln(errs, err)
			return 1
		}
		_ = enc.Encode(askCtx)
		return 0

	case verb == "call":
		return askCall(ctx, socket, rest, out, errs)

	case len(rest) != 1:
		return usageOut()
	}

	id := rest[0]
	client, err := api.Dial(socket)
	if err != nil {
		if verb == "apply" || verb == "undo" {
			_ = enc.Encode(ask.ApplyResult{Code: "failed", Said: "Hikari daemon is not running"})
		} else {
			fmt.Fprintln(errs, err)
		}
		return 1
	}
	defer client.Close()

	switch verb {
	case "show":
		var raw json.RawMessage
		if err := client.Call("ask.show", map[string]any{"id": id}, &raw); err != nil {
			fmt.Fprintln(errs, rpcMessage(err))
			return 1
		}
		fmt.Fprintln(out, string(raw))
		return 0

	case "apply":
		var res ask.ApplyResult
		if err := client.CallTimeout("ask.apply", map[string]any{"id": id}, &res, askApplyTimeout); err != nil {
			res = ask.ApplyResult{Code: "failed", Said: rpcMessage(err)}
		}
		_ = enc.Encode(res)
		if !res.OK {
			return 1
		}
		return 0

	case "undo":
		var res ask.ApplyResult
		if err := client.CallTimeout("ask.undo", map[string]any{"id": id}, &res, askApplyTimeout); err != nil {
			res = ask.ApplyResult{Code: "failed", Said: rpcMessage(err)}
		}
		_ = enc.Encode(res)
		if !res.OK {
			return 1
		}
		return 0

	case "drop":
		_ = client.Call("ask.drop", map[string]any{"id": id}, nil)
		return 0

	case "open":
		if err := client.Call("ask.open_target", map[string]any{"target": id}, nil); err != nil {
			fmt.Fprintln(errs, rpcMessage(err))
			return 1
		}
		// If no window is currently listening, launch hikari-ui on the target page.
		if ui, err := exec.LookPath("hikari-ui"); err == nil && !windowLockHeld() {
			cmd := exec.Command(ui, "--page", id)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if cmd.Start() == nil {
				_ = cmd.Process.Release()
			}
		}
		return 0
	}
	return usageOut()
}

func windowLockHeld() bool {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	f, err := os.OpenFile(dir+"/hikari-qml.lock", os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return true
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

func askCall(ctx context.Context, socket string, args []string, out, errs io.Writer) int {
	var gameRef, page string
	full := false
	var rest []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--json":
			full = true
		case args[i] == "--game" && i+1 < len(args):
			i++
			gameRef = args[i]
		case args[i] == "--page" && i+1 < len(args):
			i++
			page = args[i]
		default:
			rest = append(rest, args[i])
		}
	}
	if len(rest) < 1 || len(rest) > 2 {
		fmt.Fprintln(errs, askUsage)
		return 2
	}
	name := rest[0]
	raw := json.RawMessage("{}")
	if len(rest) == 2 {
		raw = json.RawMessage(rest[1])
	}
	askCtx := envAskContext()
	if gameRef != "" {
		askCtx.Data.Game = gameRef
	}
	if page != "" {
		askCtx.Data.Page = page
	}

	// Validate & coerce through the same schema check MCP uses.
	var matched *ask.ToolSpec
	for _, t := range ask.Tools() {
		if t.Name == name {
			tc := t
			matched = &tc
			break
		}
	}
	if matched == nil {
		fmt.Fprintf(errs, "there is no tool %q\n", name)
		return 1
	}
	coerced, err := ask.CoerceAndValidateArgs(*matched, raw)
	if err != nil {
		fmt.Fprintln(errs, err)
		return 1
	}

	h := &daemonMCPHandler{socket: socket, overrideCtx: &askCtx}
	ans, err := h.CallTool(ctx, name, coerced)
	if err != nil {
		fmt.Fprintln(errs, err)
		return 1
	}
	if full {
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		sc := map[string]any{}
		if ans.Plan != nil {
			sc["plan"] = ans.Plan
		}
		if ans.Show != nil {
			sc["show"] = ask.FormatShow(ans.Show)
		}
		_ = enc.Encode(map[string]any{"text": ans.Text, "structuredContent": sc})
		return 0
	}
	fmt.Fprintln(out, ans.Text)
	return 0
}

func envAskContext() ask.AskContext {
	var ctx ask.AskContext
	if raw := os.Getenv("RYOKU_ASK_CONTEXT"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &ctx)
	}
	if os.Getenv("RYOKU_ASK_AGENT") == "1" {
		ctx.Data.Agent = true
	}
	return ctx
}

type daemonMCPHandler struct {
	socket      string
	overrideCtx *ask.AskContext
}

func (h *daemonMCPHandler) context() *ask.AskContext {
	if h.overrideCtx != nil {
		return h.overrideCtx
	}
	c := envAskContext()
	if c.Where == "" && c.Data == (ask.AskData{}) {
		return nil
	}
	return &c
}

func (h *daemonMCPHandler) Instructions(ctx context.Context) string {
	client, err := api.Dial(h.socket)
	if err != nil {
		return ask.DefaultInstructions
	}
	defer client.Close()
	params := map[string]any{}
	if c := h.context(); c != nil {
		params["context"] = c
	}
	var res struct {
		Instructions string `json:"instructions"`
	}
	if err := client.CallTimeout("ask.instructions", params, &res, 5*time.Second); err != nil || res.Instructions == "" {
		return ask.DefaultInstructions
	}
	return res.Instructions
}

func (h *daemonMCPHandler) CallTool(ctx context.Context, name string, args json.RawMessage) (ask.ToolAnswer, error) {
	if err := ctx.Err(); err != nil {
		return ask.ToolAnswer{}, err
	}
	client, err := api.Dial(h.socket)
	if err != nil {
		return ask.ToolAnswer{}, errors.New("Hikari daemon is not running")
	}
	defer client.Close()
	// Abort the in-flight RPC promptly if the MCP caller cancels this request.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = client.Close()
		case <-done:
		}
	}()
	params := map[string]any{
		"name":      name,
		"arguments": json.RawMessage(args),
	}
	if c := h.context(); c != nil {
		params["context"] = c
	}
	var raw json.RawMessage
	if err := client.CallTimeout("ask.tool", params, &raw, 180*time.Second); err != nil {
		if ctx.Err() != nil {
			return ask.ToolAnswer{}, ctx.Err()
		}
		return ask.ToolAnswer{}, errors.New(rpcMessage(err))
	}
	// PlainWhy errors are serialized as {error, plain: true} so the MCP server
	// can wrap them with Ryoni's exact refusal prefix.
	var plainCheck struct {
		Error string `json:"error"`
		Plain bool   `json:"plain"`
	}
	if json.Unmarshal(raw, &plainCheck) == nil && plainCheck.Plain && plainCheck.Error != "" {
		return ask.ToolAnswer{}, ask.PlainWhy(plainCheck.Error)
	}
	var ans ask.ToolAnswer
	if err := json.Unmarshal(raw, &ans); err != nil {
		return ask.ToolAnswer{}, err
	}
	return ans, nil
}

func rpcMessage(err error) string {
	var re *api.Error
	if errors.As(err, &re) {
		return re.Message
	}
	return err.Error()
}

// ── CLI Wine prefix management (`hikari wine prefix ...`) ──

func winePrefixCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: hikari wine prefix list|inspect|init|repair|reset|stop|overrides|extras|winetricks ...")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		fs := flag.NewFlagSet("wine prefix list", flag.ExitOnError)
		c := addCommon(fs)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		var raw json.RawMessage
		if err := dial(c).Call("wine.prefix.list", nil, &raw); err != nil {
			return err
		}
		if c.json {
			return c.printRaw(raw)
		}
		var res struct {
			Prefixes []struct {
				Path         string   `json:"path"`
				Exists       bool     `json:"exists"`
				HasSystemReg bool     `json:"has_system_reg"`
				HasSysWOW64  bool     `json:"has_syswow64"`
				SizeBytes    int64    `json:"size_bytes"`
				Games        []string `json:"games"`
				Issues       []string `json:"issues"`
			} `json:"prefixes"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		for _, p := range res.Prefixes {
			state := "ok"
			if !p.Exists {
				state = "missing"
			} else if len(p.Issues) > 0 {
				state = "issues: " + strings.Join(p.Issues, "; ")
			}
			games := ""
			if len(p.Games) > 0 {
				games = "  [" + strings.Join(p.Games, ", ") + "]"
			}
			fmt.Printf("%-50s %5d MiB  %s%s\n", p.Path, p.SizeBytes/(1024*1024), state, games)
		}
		return nil

	case "inspect", "init", "repair", "reset", "stop":
		fs := flag.NewFlagSet("wine prefix "+sub, flag.ExitOnError)
		c := addCommon(fs)
		prefix := fs.String("prefix", "", "explicit prefix path")
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		params, err := buildPrefixParams(fs.Args(), *prefix)
		if err != nil {
			return fmt.Errorf("usage: hikari wine prefix %s <store> <id> | --prefix PATH", sub)
		}
		var raw json.RawMessage
		if err := dial(c).CallTimeout("wine.prefix."+sub, params, &raw, askApplyTimeout); err != nil {
			return err
		}
		return c.printRaw(raw)

	case "overrides":
		fs := flag.NewFlagSet("wine prefix overrides", flag.ExitOnError)
		c := addCommon(fs)
		prefix := fs.String("prefix", "", "explicit prefix path")
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		pos := fs.Args()
		var gamePos, kvPos []string
		for _, a := range pos {
			if strings.Contains(a, "=") {
				kvPos = append(kvPos, a)
			} else {
				gamePos = append(gamePos, a)
			}
		}
		params, err := buildPrefixParams(gamePos, *prefix)
		if err != nil || len(kvPos) == 0 {
			return fmt.Errorf("usage: hikari wine prefix overrides [<store> <id> | --prefix PATH] dll=mode ...")
		}
		set := map[string]string{}
		for _, kv := range kvPos {
			k, v, _ := strings.Cut(kv, "=")
			set[k] = v
		}
		params["set"] = set
		var raw json.RawMessage
		if err := dial(c).Call("wine.prefix.overrides", params, &raw); err != nil {
			return err
		}
		return c.printRaw(raw)

	case "extras":
		fs := flag.NewFlagSet("wine prefix extras", flag.ExitOnError)
		c := addCommon(fs)
		prefix := fs.String("prefix", "", "explicit prefix path")
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		pos := fs.Args()
		var gamePos, tools []string
		if *prefix != "" {
			tools = pos
		} else if len(pos) >= 3 {
			gamePos = pos[:2]
			tools = pos[2:]
		}
		params, err := buildPrefixParams(gamePos, *prefix)
		if err != nil || len(tools) == 0 {
			return fmt.Errorf("usage: hikari wine prefix extras (<store> <id> | --prefix PATH) dxvk|vkd3d|nvapi ...")
		}
		params["tools"] = tools
		var raw json.RawMessage
		if err := dial(c).CallTimeout("wine.prefix.extras", params, &raw, askApplyTimeout); err != nil {
			return err
		}
		return c.printRaw(raw)

	case "winetricks":
		fs := flag.NewFlagSet("wine prefix winetricks", flag.ExitOnError)
		c := addCommon(fs)
		prefix := fs.String("prefix", "", "explicit prefix path")
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		pos := fs.Args()
		var gamePos, verbs []string
		if *prefix != "" {
			verbs = pos
		} else if len(pos) >= 3 {
			gamePos = pos[:2]
			verbs = pos[2:]
		}
		params, err := buildPrefixParams(gamePos, *prefix)
		if err != nil || len(verbs) == 0 {
			return fmt.Errorf("usage: hikari wine prefix winetricks (<store> <id> | --prefix PATH) <verb> ...")
		}
		params["verbs"] = verbs
		var raw json.RawMessage
		if err := dial(c).CallTimeout("wine.prefix.winetricks", params, &raw, askApplyTimeout); err != nil {
			return err
		}
		return c.printRaw(raw)

	default:
		return fmt.Errorf("unknown wine prefix subcommand %q", sub)
	}
}

func buildPrefixParams(pos []string, prefix string) (map[string]any, error) {
	params := map[string]any{}
	if prefix != "" {
		params["prefix"] = prefix
		return params, nil
	}
	if len(pos) >= 2 {
		params["store"] = pos[0]
		params["id"] = pos[1]
		return params, nil
	}
	return nil, errors.New("missing target")
}
