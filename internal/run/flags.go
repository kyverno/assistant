package run

import (
	"fmt"
	"strings"
)

// Flags are the launcher options `kai run` accepts. Names match container/assistant.
type Flags struct {
	Build, Reset, Upgrade, NoAttach, KeepCaches bool
	Push, NoPush, Slack, NoSlack, NoOpenShell   bool
	Help                                        bool
	Org, Image, Profile, Name                   string
	Providers                                   []string
}

const helpText = `Start the assistant inside an OpenShell sandbox.

  kai run [--profile maintainer|contributor] [--image IMAGE] [--name NAME] [--provider P ...]
          [--upgrade] [--reset]

What it does, each time: checks Docker, installs OpenShell if it is missing, registers your GitHub
token with OpenShell (asked once, kept outside the sandbox), creates or starts the sandbox, applies
its network policy, and opens the assistant in it.

  --profile K    which assistant (asked if you do not say and have no sandbox yet): maintainer or contributor
  --image IMAGE  use this image (default: $ASSISTANT_IMAGE, else the image released with kai)
  --name NAME    sandbox name (default: assistant-maint, or assistant-contrib)
  --provider P   also use model provider P (anthropic, openai or nvidia)
  --upgrade      recreate the sandbox from the (new) image and keep your state
  --keep-caches  with --upgrade: also carry the downloaded toolchains and build caches
  --no-attach    set everything up but do not open the chat
  --reset        forget the stored GitHub token and ask for it again
  --push-to-fork let the assistant push branches to your own fork
  --no-push      remove that again
  --slack        post a weekday review digest to Slack (maintainer)
  --no-slack     remove that again
  --no-openshell plain Docker instead of OpenShell (less protection; uses the image launcher)
`

// Parse reads launcher-style arguments. Unknown options fail with the launcher's message.
func Parse(args []string) (Flags, error) {
	var f Flags
	for i := 0; i < len(args); i++ {
		a := args[i]
		need := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("unknown option: %s (see --help)", a)
			}
			i++
			return args[i], nil
		}
		switch a {
		case "--build":
			f.Build = true
		case "--org":
			v, err := need()
			if err != nil {
				return f, err
			}
			f.Org = v
		case "--image":
			v, err := need()
			if err != nil {
				return f, err
			}
			f.Image = v
		case "--profile":
			v, err := need()
			if err != nil {
				return f, err
			}
			f.Profile = v
		case "--name":
			v, err := need()
			if err != nil {
				return f, err
			}
			f.Name = v
		case "--provider":
			v, err := need()
			if err != nil {
				return f, err
			}
			f.Providers = append(f.Providers, v)
		case "--upgrade":
			f.Upgrade = true
		case "--no-attach":
			f.NoAttach = true
		case "--keep-caches":
			f.KeepCaches = true
		case "--reset":
			f.Reset = true
		case "--push-to-fork":
			f.Push = true
		case "--no-push":
			f.NoPush = true
		case "--slack":
			f.Slack = true
		case "--no-slack":
			f.NoSlack = true
		case "--no-openshell":
			f.NoOpenShell = true
		case "-h", "--help":
			f.Help = true
		default:
			return f, fmt.Errorf("unknown option: %s (see --help)", a)
		}
	}
	return f, nil
}

// Help is the text `kai run --help` prints.
func Help() string { return helpText }

func validSandboxName(name string) bool {
	if name == "" || len(name) > 19 {
		return false
	}
	for i, c := range name {
		ok := c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-'
		if !ok {
			return false
		}
		if (i == 0 || i == len(name)-1) && c == '-' {
			return false
		}
	}
	return true
}

func validRepo(s string) bool {
	owner, repo, ok := strings.Cut(s, "/")
	if !ok || owner == "" || repo == "" || repo == "." || repo == ".." {
		return false
	}
	if !isAlnum(rune(owner[0])) {
		return false
	}
	for _, c := range owner[1:] {
		if !isAlnum(c) && c != '_' && c != '.' && c != '-' {
			return false
		}
	}
	for _, c := range repo {
		if !isAlnum(c) && c != '_' && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

func isAlnum(c rune) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

func validOpenShellVersion(v string) bool {
	if v == "" {
		return false
	}
	for _, c := range v {
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '+' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func validPackName(name string) bool {
	if name == "" {
		return false
	}
	c := rune(name[0])
	if !isAlnum(c) {
		return false
	}
	for _, c := range name[1:] {
		if !isAlnum(c) && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func checkOrg(flags Flags, getenv func(string) string) error {
	org := flags.Org
	if org == "" && getenv != nil {
		org = getenv("ASSISTANT_ORG")
	}
	if org == "" {
		org = "kyverno"
	}
	if !validPackName(org) {
		return fmt.Errorf("'%s' is not a valid pack name", org)
	}
	if !flags.Build && org != "kyverno" {
		return fmt.Errorf("--org NAME bakes your pack into an image you build: add --build (the published image reads your pack from <owner>/.github/assistant-org.yaml instead)")
	}
	return nil
}

func providerEnvVar(p string) (string, bool) {
	switch p {
	case "anthropic":
		return "ANTHROPIC_API_KEY", true
	case "openai":
		return "OPENAI_API_KEY", true
	case "nvidia":
		return "NVIDIA_API_KEY", true
	}
	return "", false
}
