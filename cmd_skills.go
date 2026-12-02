package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/skill"
	"github.com/spf13/cobra"
)

func newSkillsCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skills",
		Short: cmdmeta.Short("skills"),
	}
	cmd.AddCommand(newSkillsListCmd(app), newSkillsInstallCmd(app), newSkillsPathCmd(app))
	return cmd
}

func newSkillsPathCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "path <skill>",
		Short: cmdmeta.Short("skills", "path"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSkillsPath(app, args[0], cmd.OutOrStdout())
		},
	}
}

// runSkillsPath prints the folder skill name resolves to, the first match
// in the skill paths, so one skill's scripts can call another's.
func runSkillsPath(app *App, name string, out io.Writer) error {
	resolved, err := (skill.Resolver{SearchPaths: app.Config.Skills.Paths}).Resolve(name)
	if errors.Is(err, skill.ErrNotFound) {
		return fmt.Errorf("skill %s not found in the skill paths", name)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, resolved.Path)
	return err
}

// librarySkillsRel is the shared skills library inside the Polaris repo.
const librarySkillsRel = "library/skills"

func newSkillsInstallCmd(app *App) *cobra.Command {
	var from string
	cmd := &cobra.Command{
		Use:   "install",
		Short: cmdmeta.Short("skills", "install"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			projectDir, err := app.ProjectDir()
			if err != nil {
				return err
			}
			src := filepath.Join(projectDir, librarySkillsRel)
			if cmd.Flags().Changed("from") {
				callerWD, err := app.callerDir()
				if err != nil {
					return err
				}
				src = resolveAgainst(callerWD, from)
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("resolve home directory: %w", err)
			}
			return runSkillsInstall(cmd.OutOrStdout(), src, filepath.Join(home, ".polaris", "skills"))
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "Skills library to link from (default: <project>/library/skills)")
	return cmd
}

// skillLink is one symlink runSkillsInstall creates or finds in place.
type skillLink struct {
	name, target, link string
	exists             bool
}

// runSkillsInstall links every skill folder in src into dest as an absolute
// symlink. Links that already point at the right folder are left alone, so
// running it again changes nothing. It checks every name before creating
// anything and refuses when dest holds a real file or folder, or a symlink to
// somewhere else, under a library skill's name.
func runSkillsInstall(out io.Writer, src, dest string) error {
	src, err := filepath.Abs(src)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", src, err)
	}
	targets, err := librarySkillDirs(src)
	if err != nil {
		return err
	}

	var links []skillLink
	var conflicts []string
	seen := make(map[string]string)
	for _, target := range targets {
		name := filepath.Base(target)
		if first, ok := seen[name]; ok {
			conflicts = append(conflicts, fmt.Sprintf("%s and %s are both named %s", first, target, name))
			continue
		}
		seen[name] = target
		l := skillLink{name: name, target: target, link: filepath.Join(dest, name)}
		info, err := os.Lstat(l.link)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return fmt.Errorf("stat %s: %w", l.link, err)
		case info.Mode()&os.ModeSymlink == 0:
			conflicts = append(conflicts, fmt.Sprintf("%s is not a symlink", l.link))
			continue
		default:
			current, err := os.Readlink(l.link)
			if err != nil {
				return fmt.Errorf("read link %s: %w", l.link, err)
			}
			if current != target {
				conflicts = append(conflicts, fmt.Sprintf("%s links to %s, not %s", l.link, current, target))
				continue
			}
			l.exists = true
		}
		links = append(links, l)
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("skills install: remove these, then run it again:\n  %s", strings.Join(conflicts, "\n  "))
	}
	if len(links) == 0 {
		return fmt.Errorf("no skills found in %s", src)
	}

	if err := os.MkdirAll(dest, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dest, err)
	}
	removed, err := removeDeadSkillLinks(out, src, dest)
	if err != nil {
		return err
	}
	linked := 0
	for _, l := range links {
		if l.exists {
			continue
		}
		if err := os.Symlink(l.target, l.link); err != nil {
			return fmt.Errorf("link %s: %w", l.name, err)
		}
		fmt.Fprintf(out, "linked %s -> %s\n", l.link, l.target)
		linked++
	}
	fmt.Fprintf(out, "%d linked, %d already linked, %d removed, in %s\n", linked, len(links)-linked, removed, dest)
	return nil
}

// librarySkillDirs lists the skill folders in src, the library: each folder
// holding a SKILL.md, and each such folder one level inside a group folder,
// one without a SKILL.md, such as official.
func librarySkillDirs(src string) ([]string, error) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return nil, fmt.Errorf("read skills library: %w", err)
	}
	var dirs []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(src, entry.Name())
		if hasSkillMD(dir) {
			dirs = append(dirs, dir)
			continue
		}
		group, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("read skills group %s: %w", dir, err)
		}
		for _, member := range group {
			if member.IsDir() && hasSkillMD(filepath.Join(dir, member.Name())) {
				dirs = append(dirs, filepath.Join(dir, member.Name()))
			}
		}
	}
	return dirs, nil
}

func hasSkillMD(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "SKILL.md"))
	return err == nil && !info.IsDir()
}

// removeDeadSkillLinks removes the links in dest that an install made into
// src, the library, whose skill folder is gone: deleted from the library
// since. Each removal is reported. A link to anywhere else, dead or not,
// and every real file or folder are not the install's, and stay.
func removeDeadSkillLinks(out io.Writer, src, dest string) (int, error) {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", dest, err)
	}
	removed := 0
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		link := filepath.Join(dest, entry.Name())
		target, err := os.Readlink(link)
		if err != nil {
			return removed, fmt.Errorf("read link %s: %w", link, err)
		}
		if parent := filepath.Dir(target); parent != src && filepath.Dir(parent) != src {
			continue
		}
		if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := os.Remove(link); err != nil {
			return removed, fmt.Errorf("remove %s: %w", link, err)
		}
		fmt.Fprintf(out, "removed %s: its skill %s is gone from the library\n", link, target)
		removed++
	}
	return removed, nil
}

func newSkillsListCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: cmdmeta.Short("skills", "list"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSkillsList(app)
		},
	}
}

func runSkillsList(app *App) error {
	resolver := skill.Resolver{SearchPaths: app.Config.Skills.Paths}
	infos, err := resolver.List()
	if err != nil {
		return err
	}

	for _, info := range infos {
		fmt.Fprintf(
			os.Stdout,
			"%s\t%s\t%t\t%s\n",
			info.Name,
			info.SourcePath,
			info.HasSkillMD,
			info.Path,
		)
	}

	return nil
}
