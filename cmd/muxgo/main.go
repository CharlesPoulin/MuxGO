package main

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/lipgloss"
)

const previewLineLimit = 220

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"

	titleStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	labelStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	dividerStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	noteStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			printVersion(os.Stdout)
			return
		case "internal-preview":
			if err := runPreview(os.Args[2:]); err != nil {
				fatal(err)
			}
			return
		case "internal-edit":
			if err := runEditor(os.Args[2:]); err != nil {
				fatal(err)
			}
			return
		}
	}

	if err := runLauncher(os.Args[1:]); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "muxgo:", err)
	os.Exit(1)
}

func runLauncher(args []string) error {
	fs := flag.NewFlagSet("muxgo", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		dir      string
		session  string
		noAttach bool
		showVer  bool
	)

	fs.StringVar(&dir, "dir", ".", "directory to open")
	fs.StringVar(&session, "session", "", "override tmux session name")
	fs.BoolVar(&noAttach, "no-attach", false, "create the session without attaching")
	fs.BoolVar(&showVer, "version", false, "print version")

	if err := fs.Parse(args); err != nil {
		return formatFlagError(err)
	}
	if showVer {
		printVersion(os.Stdout)
		return nil
	}

	targetDir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve directory: %w", err)
	}

	repoRoot, err := gitRoot(targetDir)
	if err != nil {
		return errors.New("run muxgo inside a git repository, because the second tab depends on lazygit")
	}

	if err := requireCommands("tmux", "codex", "lazygit", "git", "code"); err != nil {
		return err
	}

	if session == "" {
		session = deriveSessionName(repoRoot)
	}

	if sessionExists(session) {
		if noAttach {
			fmt.Printf("session %q already exists\n", session)
			return nil
		}
		return attachSession(session)
	}

	helperPath, err := stageHelperBinary()
	if err != nil {
		return err
	}

	stateDir, err := sessionStateDir(session)
	if err != nil {
		return err
	}

	stateFile := filepath.Join(stateDir, "selected-file")
	configPath := filepath.Join(stateDir, "lazygit.yml")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}

	if err := os.WriteFile(configPath, []byte(buildLazygitConfig(helperPath, repoRoot, stateFile)), 0o644); err != nil {
		return fmt.Errorf("write lazygit config: %w", err)
	}

	if err := createSession(session, repoRoot, helperPath, configPath, stateFile); err != nil {
		return err
	}

	if noAttach {
		fmt.Printf("created session %q\n", session)
		return nil
	}

	return attachSession(session)
}

func formatFlagError(err error) error {
	var builder strings.Builder
	builder.WriteString(err.Error())
	builder.WriteString("\n\n")
	builder.WriteString("usage: muxgo [--dir PATH] [--session NAME] [--no-attach] [--version]")
	return errors.New(builder.String())
}

func printVersion(w io.Writer) {
	fmt.Fprintf(w, "MuxGO %s\ncommit: %s\nbuilt: %s\n", version, commit, date)
}

func runPreview(args []string) error {
	fs := flag.NewFlagSet("internal-preview", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		repo      string
		stateFile string
	)

	fs.StringVar(&repo, "repo", "", "git repository root")
	fs.StringVar(&stateFile, "state-file", "", "path to selected file state")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if repo == "" {
		return errors.New("missing --repo")
	}

	updates := make(chan os.Signal, 1)
	signal.Notify(updates, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(updates)

	var lastFrame string
	ticker := time.NewTicker(700 * time.Millisecond)
	defer ticker.Stop()

	for {
		frame, err := renderPreview(repo, stateFile)
		if err != nil {
			frame = clearScreen() + "muxgo preview error\n\n" + err.Error() + "\n"
		}
		if frame != lastFrame {
			fmt.Print(frame)
			lastFrame = frame
		}

		select {
		case <-ticker.C:
		case <-updates:
			return nil
		}
	}
}

func runEditor(args []string) error {
	fs := flag.NewFlagSet("internal-edit", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		repo      string
		stateFile string
		filename  string
		line      int
	)

	fs.StringVar(&repo, "repo", "", "git repository root")
	fs.StringVar(&stateFile, "state-file", "", "path to selected file state")
	fs.StringVar(&filename, "filename", "", "file to open")
	fs.IntVar(&line, "line", 0, "line to open")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if filename == "" {
		return errors.New("missing --filename")
	}

	resolved, err := resolveTargetFile(repo, filename)
	if err != nil {
		return err
	}

	if stateFile != "" {
		if err := os.MkdirAll(filepath.Dir(stateFile), 0o755); err != nil {
			return fmt.Errorf("prepare state file: %w", err)
		}
		if err := os.WriteFile(stateFile, []byte(resolved), 0o644); err != nil {
			return fmt.Errorf("write selected file state: %w", err)
		}
	}

	editor, err := exec.LookPath("code")
	if err != nil {
		return errors.New("could not find `code`; install VS Code in WSL or add it to PATH")
	}

	cmd := exec.Command(editor, buildCodeArgs(repo, resolved, line)...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func buildCodeArgs(repo, file string, line int) []string {
	args := []string{"--reuse-window", "--wait"}
	if repo != "" {
		args = append(args, repo)
	}
	if line > 0 {
		args = append(args, "--goto", fmt.Sprintf("%s:%d:1", file, line))
	} else {
		args = append(args, "--goto", fmt.Sprintf("%s:1:1", file))
	}
	return args
}

func requireCommands(names ...string) error {
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			return fmt.Errorf("missing required command %q in PATH", name)
		}
	}
	return nil
}

func gitRoot(dir string) (string, error) {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

func deriveSessionName(dir string) string {
	base := filepath.Base(dir)
	base = strings.ToLower(base)
	base = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r
		case r >= '0' && r <= '9':
			return r
		case r == '-' || r == '_':
			return r
		default:
			return '-'
		}
	}, base)
	base = strings.Trim(base, "-")
	if base == "" {
		base = "workspace"
	}

	sum := sha1.Sum([]byte(dir))
	return fmt.Sprintf("%s-%x", base, sum[:3])
}

func sessionExists(name string) bool {
	cmd := exec.Command("tmux", "has-session", "-t", name)
	return cmd.Run() == nil
}

func attachSession(name string) error {
	args := []string{"attach-session", "-t", name}
	if os.Getenv("TMUX") != "" {
		args = []string{"switch-client", "-t", name}
	}
	cmd := exec.Command("tmux", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func stageHelperBinary() (string, error) {
	execPath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate executable: %w", err)
	}

	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("locate cache directory: %w", err)
	}

	helperPath := filepath.Join(cacheDir, "muxgo", "bin", "muxgo-helper")
	if err := os.MkdirAll(filepath.Dir(helperPath), 0o755); err != nil {
		return "", fmt.Errorf("create helper directory: %w", err)
	}

	src, err := os.Open(execPath)
	if err != nil {
		return "", fmt.Errorf("open executable: %w", err)
	}
	defer src.Close()

	info, err := src.Stat()
	if err != nil {
		return "", fmt.Errorf("stat executable: %w", err)
	}

	dst, err := os.OpenFile(helperPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm()|0o111)
	if err != nil {
		return "", fmt.Errorf("create helper binary: %w", err)
	}
	defer dst.Close()

	if _, err := io.Copy(dst, src); err != nil {
		return "", fmt.Errorf("copy helper binary: %w", err)
	}

	return helperPath, nil
}

func sessionStateDir(session string) (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("locate cache directory: %w", err)
	}
	return filepath.Join(cacheDir, "muxgo", "sessions", session), nil
}

func buildLazygitConfig(helperPath, repoRoot, stateFile string) string {
	editCommand := shellCommand(
		helperPath,
		"internal-edit",
		"--repo", repoRoot,
		"--state-file", stateFile,
		"--filename", "{{filename}}",
	)
	editAtLine := shellCommand(
		helperPath,
		"internal-edit",
		"--repo", repoRoot,
		"--state-file", stateFile,
		"--filename", "{{filename}}",
		"--line", "{{line}}",
	)

	return fmt.Sprintf(`gui:
  mouseEvents: true
  showCommandLog: true
  showBottomLine: true
  border: rounded
os:
  edit: %q
  editAtLineAndWait: %q
`, editCommand, editAtLine)
}

func createSession(session, repoRoot, helperPath, configPath, stateFile string) error {
	if err := tmux("new-session", "-d", "-s", session, "-n", "work", "-c", repoRoot); err != nil {
		return err
	}

	workTarget := session + ":work"
	workPane := workTarget
	if err := tmux("split-window", "-v", "-p", "50", "-t", workPane, "-c", repoRoot); err != nil {
		return err
	}

	workPanes, err := orderedPanes(workTarget, "#{pane_top}")
	if err != nil {
		return err
	}
	if len(workPanes) < 2 {
		return fmt.Errorf("expected 2 panes in %s, found %d", workTarget, len(workPanes))
	}

	if err := sendKeys(workPanes[0], shellCommand("codex")); err != nil {
		return err
	}

	if err := tmux("new-window", "-d", "-t", session, "-n", "git", "-c", repoRoot); err != nil {
		return err
	}

	gitTarget := session + ":git"
	gitPane := gitTarget
	if err := tmux("split-window", "-h", "-p", "50", "-t", gitPane, "-c", repoRoot); err != nil {
		return err
	}

	gitPanes, err := orderedPanes(gitTarget, "#{pane_left}")
	if err != nil {
		return err
	}
	if len(gitPanes) < 2 {
		return fmt.Errorf("expected 2 panes in %s, found %d", gitTarget, len(gitPanes))
	}

	previewCmd := shellCommand(
		helperPath,
		"internal-preview",
		"--repo", repoRoot,
		"--state-file", stateFile,
	)
	if err := sendKeys(gitPanes[0], previewCmd); err != nil {
		return err
	}

	lazygitCmd := shellCommand("lazygit", "--use-config-file", configPath)
	if err := sendKeys(gitPanes[1], lazygitCmd); err != nil {
		return err
	}

	if err := tmux("select-pane", "-t", workPanes[0]); err != nil {
		return err
	}
	if err := tmux("select-window", "-t", workTarget); err != nil {
		return err
	}
	return nil
}

func tmux(args ...string) error {
	cmd := exec.Command("tmux", args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("tmux %s: %v\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return nil
}

func sendKeys(target, command string) error {
	return tmux("send-keys", "-t", target, command, "C-m")
}

func orderedPanes(target, orderFormat string) ([]string, error) {
	output, err := commandOutput("tmux", "list-panes", "-t", target, "-F", orderFormat+" #{pane_id}")
	if err != nil {
		return nil, fmt.Errorf("list panes for %s: %w", target, err)
	}

	type pane struct {
		order int
		id    string
	}

	var panes []pane
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		order, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		panes = append(panes, pane{
			order: order,
			id:    fields[1],
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	sort.Slice(panes, func(i, j int) bool {
		return panes[i].order < panes[j].order
	})

	ordered := make([]string, 0, len(panes))
	for _, pane := range panes {
		ordered = append(ordered, pane.id)
	}
	return ordered, nil
}

func shellCommand(parts ...string) string {
	quoted := make([]string, 0, len(parts))
	for _, part := range parts {
		quoted = append(quoted, shellQuote(part))
	}
	return strings.Join(quoted, " ")
}

func shellQuote(input string) string {
	if input == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(input, "'", `'"'"'`) + "'"
}

func renderPreview(repo, stateFile string) (string, error) {
	target, err := preferredTargetFile(repo, stateFile)
	if err != nil {
		return "", err
	}

	var body string
	switch {
	case target == "":
		status, statusErr := commandOutput("git", "-C", repo, "status", "--short")
		if statusErr != nil || strings.TrimSpace(status) == "" {
			body = "No modified files yet.\n\nOpen lazygit in the right pane, select a file, and press `e` to open it in VS Code.\n"
		} else {
			body = "No preview target selected yet.\n\nCurrent repository status:\n\n" + status
		}
	default:
		body, err = renderFilePreview(repo, target)
		if err != nil {
			body = "Preview unavailable\n\n" + err.Error() + "\n"
		}
	}

	header := []string{
		titleStyle.Render("MuxGO Git Preview"),
		"",
		labelStyle.Render("Repo: ") + repo,
	}
	if target != "" {
		rel, relErr := filepath.Rel(repo, target)
		if relErr != nil {
			rel = target
		}
		header = append(header, labelStyle.Render("File: ")+rel)
	} else {
		header = append(header, labelStyle.Render("File: ")+noteStyle.Render("none selected"))
	}
	header = append(header, dividerStyle.Render(strings.Repeat("=", 72)), "")

	return clearScreen() + strings.Join(header, "\n") + body, nil
}

func preferredTargetFile(repo, stateFile string) (string, error) {
	if stateFile != "" {
		if data, err := os.ReadFile(stateFile); err == nil {
			target := strings.TrimSpace(string(data))
			if target != "" {
				if filepath.IsAbs(target) {
					return target, nil
				}
				return filepath.Join(repo, target), nil
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}

	status, err := commandOutput("git", "-C", repo, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", nil
	}

	scanner := bufio.NewScanner(strings.NewReader(status))
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 4 {
			continue
		}
		path := strings.TrimSpace(line[3:])
		if path == "" {
			continue
		}
		if strings.Contains(path, " -> ") {
			parts := strings.Split(path, " -> ")
			path = parts[len(parts)-1]
		}
		return filepath.Join(repo, path), nil
	}
	return "", scanner.Err()
}

func renderFilePreview(repo, target string) (string, error) {
	if !filepath.IsAbs(target) {
		target = filepath.Join(repo, target)
	}

	rel, err := filepath.Rel(repo, target)
	if err != nil {
		rel = target
	}

	diff, _ := commandOutput("git", "-C", repo, "--no-pager", "diff", "--color=always", "--", rel)
	cachedDiff, _ := commandOutput("git", "-C", repo, "--no-pager", "diff", "--cached", "--color=always", "--", rel)

	var builder strings.Builder
	if strings.TrimSpace(diff) != "" {
		builder.WriteString(labelStyle.Render("Working tree diff"))
		builder.WriteString("\n\n")
		builder.WriteString(limitLines(diff, previewLineLimit))
	}
	if strings.TrimSpace(cachedDiff) != "" {
		if builder.Len() > 0 {
			builder.WriteString("\n\n")
		}
		builder.WriteString(labelStyle.Render("Staged diff"))
		builder.WriteString("\n\n")
		builder.WriteString(limitLines(cachedDiff, previewLineLimit))
	}
	if builder.Len() > 0 {
		return builder.String(), nil
	}

	data, err := os.ReadFile(target)
	if err != nil {
		return "", fmt.Errorf("read file: %w", err)
	}

	builder.WriteString(labelStyle.Render("File content"))
	builder.WriteString("\n\n")
	builder.WriteString(numberedLines(data, previewLineLimit))
	return builder.String(), nil
}

func limitLines(input string, maxLines int) string {
	scanner := bufio.NewScanner(strings.NewReader(input))
	var builder strings.Builder
	count := 0
	for scanner.Scan() {
		builder.WriteString(scanner.Text())
		builder.WriteByte('\n')
		count++
		if count >= maxLines {
			builder.WriteString("\n... output truncated ...\n")
			break
		}
	}
	if builder.Len() == 0 {
		return input
	}
	return strings.TrimRight(builder.String(), "\n")
}

func numberedLines(data []byte, maxLines int) string {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	var builder strings.Builder
	lineNo := 1
	for scanner.Scan() {
		fmt.Fprintf(&builder, "%s  %s\n", noteStyle.Render(fmt.Sprintf("%4d", lineNo)), scanner.Text())
		lineNo++
		if lineNo > maxLines {
			builder.WriteString("\n")
			builder.WriteString(noteStyle.Render("... output truncated ..."))
			builder.WriteByte('\n')
			break
		}
	}
	if builder.Len() == 0 {
		return noteStyle.Render("(empty file)") + "\n"
	}
	return strings.TrimRight(builder.String(), "\n")
}

func resolveTargetFile(repo, filename string) (string, error) {
	if filepath.IsAbs(filename) {
		return filepath.Clean(filename), nil
	}
	base := repo
	if base == "" {
		var err error
		base, err = os.Getwd()
		if err != nil {
			return "", fmt.Errorf("resolve working directory: %w", err)
		}
	}
	return filepath.Clean(filepath.Join(base, filename)), nil
}

func commandOutput(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", err
	}
	return string(output), nil
}

func clearScreen() string {
	return "\033[H\033[2J"
}
