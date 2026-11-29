package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/amterp/agentic-arma/internal/localstate"
	"github.com/amterp/ra"
)

const preferencesFile = "preferences.md"
const preferencesMaxBytes = 64 << 10
const preferencesHeading = "# Mission-making preferences\n\n"

const preferencesNote = "These are the user's own preferences for how missions are made. Follow them unless the user's request for this mission says otherwise. When the user states another, add it with `aarma preferences add`. To change or remove one, edit the file at path, which is plain Markdown."

type preferencesCommand struct {
	used, add *bool
	text      *string
}

func registerPreferences(root *ra.Cmd, stdout io.Writer) preferencesCommand {
	group := newCommand("preferences", "Print the user's mission-making preferences and the path of the Markdown file that holds them. Read them before building or changing a mission.", stdout)
	add := newCommand("add", "Add one preference as a new line at the end of the file.", stdout)
	return preferencesCommand{
		used: must(root.RegisterCmd(group)),
		add:  must(group.RegisterCmd(add)),
		text: must(ra.NewString("text").SetUsage("The preference, on one line, in the user's terms.").Register(add)),
	}
}

func (c preferencesCommand) run(stdout, stderr io.Writer, deps Dependencies) int {
	op := "preferences"
	if *c.add {
		op = "preferences add"
	}
	local, err := deps.appData()
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: locate Local AppData: %v. The preferences file lives in aarma under it; run the Windows binary, aarma.exe\n", name, op, err)
		return exitFailed
	}
	dir := filepath.Join(local, name)
	path := filepath.Join(dir, preferencesFile)
	if *c.add {
		return addPreference(stdout, stderr, dir, path, *c.text)
	}
	text, exists, err := readPreferences(dir)
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v. No preferences were read, so a mission built now would not follow them. Fix or move the file at %s; it must be a plain Markdown file of at most %d bytes\n", name, op, err, path, preferencesMaxBytes)
		return exitFailed
	}
	return printResult(stdout, stderr, op, struct {
		Path   string `json:"path"`
		Exists bool   `json:"exists"`
		Text   string `json:"text"`
		Note   string `json:"note"`
	}{path, exists, text, preferencesNote})
}

func readPreferences(dir string) (string, bool, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer root.Close()
	file, _, err := openPreferences(root, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, preferencesMaxBytes+1))
	if err != nil {
		return "", false, err
	}
	if len(body) > preferencesMaxBytes {
		return "", false, fmt.Errorf("%s grew past %d bytes while it was read", preferencesFile, preferencesMaxBytes)
	}
	return string(body), true, nil
}

// openPreferences refuses anything but a regular file within the size
// limit, so a link or a huge file is never followed or read whole.
func openPreferences(root *os.Root, flag int) (*os.File, int64, error) {
	info, err := root.Lstat(preferencesFile)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%s is not a regular file", preferencesFile)
	}
	if info.Size() > preferencesMaxBytes {
		return nil, 0, fmt.Errorf("%s holds %d bytes, more than %d", preferencesFile, info.Size(), preferencesMaxBytes)
	}
	file, err := root.OpenFile(preferencesFile, flag, 0600)
	return file, info.Size(), err
}

func addPreference(stdout, stderr io.Writer, dir, path, text string) int {
	const op = "preferences add"
	text = strings.TrimSpace(text)
	if text == "" {
		fmt.Fprintf(stderr, "%s %s: the preference is empty\n", name, op)
		return exitUsage
	}
	if strings.ContainsAny(text, "\r\n") {
		fmt.Fprintf(stderr, "%s %s: the preference has a line break. Add each preference on one line, with its own add\n", name, op)
		return exitUsage
	}
	if err := appendPreference(dir, text); err != nil {
		fmt.Fprintf(stderr, "%s %s: %v. The preference was not added, so later agents will not see it. Check the file at %s, or edit it by hand\n", name, op, err, path)
		return exitFailed
	}
	return printResult(stdout, stderr, op, struct {
		Path  string `json:"path"`
		Added string `json:"added"`
	}{path, text})
}

func appendPreference(dir, text string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := localstate.OpenLock(root, ".preferences.lock")
	if errors.Is(err, localstate.ErrLocked) {
		return errors.New("another aarma preferences add is writing the file; try again")
	}
	if err != nil {
		return err
	}
	defer lock.Close()

	item := "- " + text + "\n"
	tooLarge := fmt.Errorf("%s would grow past %d bytes", preferencesFile, preferencesMaxBytes)
	var prefix string
	file, size, err := openPreferences(root, os.O_RDWR|os.O_APPEND)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		prefix = preferencesHeading
		if len(prefix)+len(item) > preferencesMaxBytes {
			return tooLarge
		}
		file, err = root.OpenFile(preferencesFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
	case err != nil:
		return err
	case size > 0:
		last := make([]byte, 1)
		if _, err := file.ReadAt(last, size-1); err != nil {
			file.Close()
			return err
		}
		if last[0] != '\n' {
			prefix = "\n"
		}
	}
	line := prefix + item
	if size+int64(len(line)) > preferencesMaxBytes {
		file.Close()
		return tooLarge
	}
	_, err = io.WriteString(file, line)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

func printResult(stdout, stderr io.Writer, op string, value any) int {
	if !printJSON(stdout, stderr, op, value) {
		return exitFailed
	}
	return 0
}
