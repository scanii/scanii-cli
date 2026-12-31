package profile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// selectedFile has the name of the profile that is used without -p. It's only
// there when that isn't the one named default. No profile's own files can have
// this name or the one of its lock.
const selectedFile = "selected-profile"

func selectCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "select [name]",
		Short: "Pick your default profile, the one used without -p",
		Args:  cli.OptionalArg("name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return use(args[0])
			}
			return pick()
		},
	}
}

// pick shows the profiles, and makes the one that the person picks the default.
func pick() error {
	saved, unreadable, err := readAll()
	if err != nil {
		return err
	}
	// a file without a name is a profile that only -p "" reaches
	saved = slices.DeleteFunc(saved, func(p named) bool { return p.name == "" })
	for _, u := range unreadable {
		terminal.Warn(u.String())
	}
	if len(saved) == 0 && len(unreadable) == 0 {
		return terminal.NewMessage("there are no profiles yet. To add your API key, run ", terminal.Command(CreateHint(DefaultProfileName)), ".")
	}
	if terminal.IsJSON() || !terminal.CanAsk() {
		return terminal.NewMessage("this asks which profile to use, and there's nobody to ask. Add its name, as in ", terminal.Command("sc profile select NAME"), ".").
			Line(0, "To see the ones you have, run ", terminal.Command("sc profile list"), ".")
	}
	if len(saved) == 0 {
		return terminal.NewMessage("sc can't read any of your profiles.")
	}

	current := slices.IndexFunc(saved, func(p named) bool { return IsInUse(p.name) })
	if len(saved) == 1 && current == 0 {
		terminal.Print(terminal.Strong(terminal.Clean(saved[0].name)), " is your only profile, and already your default one.")
		return nil
	}
	choose := terminal.Choose
	if current >= 0 {
		choose = func(question string, choices []terminal.Choice) (int, error) {
			return terminal.ChooseAgain(question, choices, current)
		}
	}
	picked, err := choose("Which profile should be your default?", profileChoices(saved))
	if err != nil {
		if current < 0 {
			return terminal.NewMessage("nothing was picked, so nothing changed.")
		}
		return terminal.NewMessage("nothing was picked. Your default profile is still ", saved[current].name, ".")
	}
	return use(saved[picked].name)
}

func profileChoices(saved []named) []terminal.Choice {
	names, regions := 0, 0
	for _, p := range saved {
		names = max(names, utf8.RuneCountInString(p.name))
		regions = max(regions, utf8.RuneCountInString(p.Region()))
	}
	choices := make([]terminal.Choice, len(saved))
	for i, p := range saved {
		// no answer: use says which one it is now
		choices[i] = terminal.Choice{Row: fmt.Sprintf("%-*s  %-*s  %s", names, terminal.Clean(p.name), regions, p.Region(), p.uses())}
	}
	return choices
}

// use makes a profile the default, and says so.
func use(name string) error {
	p, changed, err := setInUse(name)
	if err != nil {
		return err
	}
	if terminal.IsJSON() {
		return terminal.WriteJSON(newProfileJSON(name, p, true))
	}
	shown := terminal.Strong(terminal.Clean(name))
	if changed {
		terminal.Success(shown + " is now your default profile")
	} else {
		terminal.Print(shown, " is already your default profile.")
	}
	return nil
}

// InUse is the name of the profile that commands use without -p. Whether the
// profile is there is for Load to say: sc must never use another one instead.
func InUse() (string, error) {
	path, err := selectedPath()
	if err != nil {
		return "", err
	}
	content, err := os.ReadFile(path) // #nosec G304 -- in the person's own config directory
	if errors.Is(err, fs.ErrNotExist) {
		// a link that leads nowhere is there, and someone made it for a reason
		if _, linkErr := os.Lstat(path); errors.Is(linkErr, fs.ErrNotExist) {
			return DefaultProfileName, nil
		}
	}
	name := strings.TrimSuffix(string(content), "\n")
	if err == nil {
		if name == "" {
			err = errors.New("the file is empty")
		} else {
			_, err = ConfigPath(name)
		}
	}
	if err != nil {
		return "", terminal.NewMessage("sc can't tell which profile is your default: ", err).
			Line(0, "To pick it again, run ", terminal.Command("sc profile select"), ". Or add ", terminal.Command("-p NAME"), " to use one just this time.")
	}
	return name, nil
}

// IsInUse reports whether commands use the named profile without -p.
func IsInUse(name string) bool {
	current, err := InUse()
	return err == nil && current == name
}

// setInUse makes a profile the one that is used without -p, and reports whether
// it wasn't already.
func setInUse(name string) (p *Profile, changed bool, err error) {
	if name == "" {
		return nil, false, ValidateName(name)
	}
	unlock, err := lockSelected()
	if err != nil {
		return nil, false, err
	}
	defer unlock()
	// with the lock, so that a profile that is being deleted can't be left selected
	p, err = Load(name)
	if err != nil {
		return nil, false, err
	}
	// some systems find the file of "work" for "Work" too, and then sc would have two
	// names for one profile
	all, err := names()
	if err != nil {
		return nil, false, err
	}
	if !slices.Contains(all, name) {
		return nil, false, notThere(name)
	}
	if IsInUse(name) {
		return p, false, nil
	}
	path, err := selectedPath()
	if err != nil {
		return nil, false, err
	}
	if name == DefaultProfileName {
		return p, true, removeFile(path)
	}
	return p, true, replaceFile(followLink(path), []byte(name+"\n"))
}

// deselect goes back to the profile named default if the named one, which was
// deleted, was in use. It reports whether it did.
func deselect(name string) (bool, error) {
	if name == DefaultProfileName {
		return false, nil
	}
	// Most deletions are of another profile, and don't have to wait for who has its
	// lock. With the lock of the selection: a pick that found the profile just before
	// it was deleted may not be written yet.
	unlock, err := lockSelected()
	if err != nil {
		return false, err
	}
	current, err := InUse()
	unlock()
	if err == nil && current != name {
		return false, nil
	}
	// first the profile, so that nobody creates it again during this, and then the
	// selection. Whoever picks only takes the second.
	profile, err := lockProfile(name, lockWait)
	if err != nil {
		return false, err
	}
	defer func() { _ = profile.Close() }()
	unlock, err = lockSelected()
	if err != nil {
		return false, err
	}
	defer unlock()
	if !IsInUse(name) {
		return false, nil
	}
	// another sc can have created it again since, and picked it
	if p, err := read(name); err == nil && !p.unused() {
		return false, nil
	}
	path, err := selectedPath()
	if err != nil {
		return false, err
	}
	return true, removeFile(path)
}

func selectedPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, selectedFile), nil
}

func lockSelected() (unlock func(), err error) {
	path, err := selectedPath()
	if err != nil {
		return nil, err
	}
	lock, err := lockFile(path+".lock", lockWait, "your default profile")
	if err != nil {
		return nil, err
	}
	return func() { _ = lock.Close() }, nil
}

// Label is how a sentence refers to the named profile. Only the one in use is
// "your default profile".
func Label(name string) string {
	shown := terminal.Clean(name)
	switch inUse := IsInUse(name); {
	case inUse && name == DefaultProfileName:
		return "your default profile"
	case inUse:
		return "your default profile (" + shown + ")"
	case name == DefaultProfileName:
		return "the profile named " + shown
	default:
		return "the " + shown + " profile"
	}
}

// PrintSelectHint says how to use the named profile without -p, if it takes one.
func PrintSelectHint(name string) {
	if !IsInUse(name) {
		terminal.Print("To use it without -p: ", terminal.Strong(argHint("select", name)))
	}
}

// notThere is the error for a profile that doesn't exist.
func notThere(name string) error {
	inUse := IsInUse(name)
	switch {
	case inUse && name != DefaultProfileName:
		return terminal.NewMessage(Label(name), " isn't there. It was signed out, or its file was removed.").
			Line(0, "To pick another one, run ", terminal.Command("sc profile select"), ". To sign in to this one again, run ", terminal.Command(LoginHint(name)), ".")
	case inUse:
		if saved, _, err := readAll(); err == nil && len(saved) > 0 {
			return terminal.NewMessage("you have no default profile yet. To pick one, run ", terminal.Command("sc profile select"), ".")
		}
		return terminal.NewMessage("sc isn't set up yet. To add your API key, run ", terminal.Command(CreateHint(name)), ".")
	default:
		return terminal.NewMessage(fmt.Sprintf("there's no %q profile. To create it, run ", name), terminal.Command(CreateHint(name)), ".")
	}
}
