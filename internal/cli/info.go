package cli

import (
	"encoding/json"
	"fmt"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/kyverno/assistant/internal/doctor"
	"github.com/kyverno/assistant/internal/image"
	"github.com/kyverno/assistant/internal/sys"
	"github.com/kyverno/assistant/internal/version"
)

type versionInfo struct {
	Version      string `json:"version"`
	Commit       string `json:"commit"`
	Date         string `json:"date"`
	Go           string `json:"go"`
	Platform     string `json:"platform"`
	Image        string `json:"image"`
	ImageVersion string `json:"imageVersion,omitempty"`
	Skew         string `json:"skew,omitempty"`
}

func newVersion(r sys.Runner) *cobra.Command {
	var short bool
	var output string
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Show the versions of kai and of the image it runs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w := cmd.OutOrStdout()
			if short {
				_, err := fmt.Fprintln(w, version.Version)
				return err
			}
			v := versionInfo{
				Version: version.Version, Commit: version.Commit, Date: version.Date,
				Go: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH, Image: version.DefaultImage(),
			}
			if _, err := r.LookPath("docker"); err == nil {
				if info := image.Inspect(cmd.Context(), r, v.Image); info.Present {
					v.ImageVersion = info.Version
					v.Skew = version.Skew(v.Version, info.Version)
				}
			}
			switch output {
			case "json":
				enc := json.NewEncoder(w)
				enc.SetIndent("", "  ")
				return enc.Encode(v)
			case "", "text":
			default:
				return fmt.Errorf("unknown output format %q (text or json)", output)
			}
			fmt.Fprintf(w, "kai      %s (commit %s, built %s, %s, %s)\n", v.Version, v.Commit, v.Date, v.Go, v.Platform)
			img := v.ImageVersion
			if img == "" {
				img = "not pulled, or no version label"
			}
			fmt.Fprintf(w, "image    %s (%s)\n", v.Image, img)
			if v.Skew != "" {
				fmt.Fprintf(w, "warning  %s\n", v.Skew)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&short, "short", false, "print only kai's version")
	cmd.Flags().StringVarP(&output, "output", "o", "text", "output format: text or json")
	return cmd
}

func newDoctor(r sys.Runner) *cobra.Command {
	var verify bool
	var output, img string
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check that this machine can run the assistant, and say how to fix what it cannot",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if img == "" {
				img = version.DefaultImage()
			}
			res := doctor.Run(cmd.Context(), r, doctor.Options{
				GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Image: img, CLIVersion: version.Version, VerifyImage: verify,
			})
			switch output {
			case "json":
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				if err := enc.Encode(res); err != nil {
					return err
				}
			case "", "text":
				doctor.Print(cmd.OutOrStdout(), res)
			default:
				return fmt.Errorf("unknown output format %q (text or json)", output)
			}
			if doctor.Failed(res) {
				return errFailedChecks
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&verify, "verify-image", false, "also verify the image's signature with cosign (needs the network)")
	cmd.Flags().StringVar(&img, "image", "", "image to check (default: the one released with kai, or $ASSISTANT_IMAGE)")
	cmd.Flags().StringVarP(&output, "output", "o", "text", "output format: text or json")
	return cmd
}

type silentError string

func (e silentError) Error() string { return string(e) }

// errFailedChecks makes kai exit 1 without printing anything more than the checks did.
const errFailedChecks = silentError("")
