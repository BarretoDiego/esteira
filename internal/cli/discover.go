package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type discoveredRepo struct {
	Path       string   `json:"path"`
	LastChange string   `json:"lastChange"`
	Recent     bool     `json:"withinSixMonths"`
	CIFiles    []string `json:"ciFiles"`
	Toolchains []string `json:"toolchains"`
	RecipeRefs []string `json:"recipeRefs"`
	Submodules bool     `json:"submodules"`
}

var discoverySkip = []string{".git", "node_modules", "vendor", "dist", "build", "target", "worktrees", "__pycache__"}
var remoteUser = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9+.-]*://)?(?:[^/@]+@)?`)

// Discover inventories committed CI configuration without fetching, editing or
// executing the projects in the scan.
func Discover(args []string) error {
	flags := flag.NewFlagSet("discover", flag.ContinueOnError)
	root := flags.String("root", ".", "root directory to scan")
	months := flags.Int("months", 12, "months of activity")
	author := flags.String("author", "", "optional git author regex for activity")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *months < 1 || *months > 120 || flags.NArg() != 0 {
		return fmt.Errorf("use esteira discover --root <dir> --months <1-120> [--author <regex>]")
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("a raiz do inventário precisa ser um diretório")
	}
	now := time.Now()
	results := map[string]discoveredRepo{}
	issues := []string{}
	err = filepath.WalkDir(abs, func(dir string, entry fs.DirEntry, walkErr error) error {
		rel, _ := filepath.Rel(abs, dir)
		if walkErr != nil {
			issues = append(issues, rel)
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		if dir != abs && (strings.HasPrefix(entry.Name(), ".") || slices.Contains(discoverySkip, entry.Name())) {
			return filepath.SkipDir
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
			return nil
		}
		item, origin, ok := inspectCheckout(dir, rel, *author, now, *months)
		if ok {
			prev, exists := results[origin]
			if !exists || strings.Compare(item.LastChange, prev.LastChange) > 0 ||
				(item.LastChange == prev.LastChange && len(item.RecipeRefs) > len(prev.RecipeRefs)) {
				results[origin] = item
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	out := make([]discoveredRepo, 0, len(results))
	for _, item := range results {
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b discoveredRepo) int { return strings.Compare(a.Path, b.Path) })
	return json.NewEncoder(os.Stdout).Encode(map[string]any{
		"root": abs, "months": *months, "repositories": out, "unreadablePaths": issues,
	})
}

func discoveryGit(dir string, args ...string) string {
	command := append([]string{"--no-optional-locks", "-C", dir}, args...)
	out, _ := exec.Command("git", command...).Output()
	return strings.TrimSpace(string(out))
}

func inspectCheckout(dir, rel, author string, now time.Time, months int) (discoveredRepo, string, bool) {
	item := discoveredRepo{Path: rel, CIFiles: []string{}, Toolchains: []string{}, RecipeRefs: []string{}}
	gitDirs := strings.Split(discoveryGit(dir, "rev-parse", "--absolute-git-dir", "--path-format=absolute", "--git-common-dir"), "\n")
	if len(gitDirs) != 2 || gitDirs[0] != gitDirs[1] {
		return item, "", false
	}
	args := []string{"log", "-1", "--format=%ct", "--branches", "--remotes", "HEAD"}
	if author != "" {
		args = append(args, "--extended-regexp", "--regexp-ignore-case", "--author="+author)
	}
	seconds, err := strconv.ParseInt(discoveryGit(dir, args...), 10, 64)
	changed := time.Unix(seconds, 0).UTC()
	if err != nil || changed.Before(now.AddDate(0, -months, 0)) {
		return item, "", false
	}
	item.LastChange = changed.Format(time.RFC3339)
	item.Recent = !changed.Before(now.AddDate(0, -6, 0))
	tools := map[string]bool{}
	for _, file := range strings.Split(discoveryGit(dir, "ls-tree", "-rz", "--name-only", "HEAD"), "\x00") {
		base := path.Base(file)
		ext := path.Ext(base)
		switch {
		case strings.HasPrefix(file, ".github/workflows/") && (ext == ".yml" || ext == ".yaml"),
			file == "bitbucket-pipelines.yml", file == ".gitlab-ci.yml", file == "azure-pipelines.yml",
			base == "Jenkinsfile", strings.HasPrefix(base, "cloudbuild") && (ext == ".yaml" || ext == ".yml"),
			file == ".circleci/config.yml":
			item.CIFiles = append(item.CIFiles, file)
		case file == ".esteira.yml":
			item.RecipeRefs = append(item.RecipeRefs, "HEAD")
		case file == ".gitmodules":
			item.Submodules = true
		case base == "go.mod":
			tools["Go"] = true
		case base == "Cargo.toml":
			tools["Rust"] = true
		case base == "package.json":
			tools["Node.js"] = true
		case base == "pyproject.toml" || base == "requirements.txt":
			tools["Python"] = true
		case base == "pubspec.yaml":
			tools["Flutter"] = true
		case base == "gradlew":
			tools["Gradle"] = true
		case base == "Package.swift" || strings.Contains(file, ".xcodeproj/"):
			tools["Swift/Xcode"] = true
		case base == "project.godot":
			tools["Godot"] = true
		case base == "Dockerfile" || strings.HasSuffix(base, ".Dockerfile"):
			tools["Docker"] = true
		}
	}
	for _, ref := range strings.Fields(discoveryGit(dir, "for-each-ref", "--format=%(refname:short)", "refs/remotes/esteira", "refs/remotes/origin/main", "refs/remotes/origin/master")) {
		if discoveryGit(dir, "ls-tree", ref, "--", ".esteira.yml") != "" {
			item.RecipeRefs = append(item.RecipeRefs, ref)
		}
	}
	if len(item.CIFiles) == 0 && len(item.RecipeRefs) == 0 {
		return item, "", false
	}
	for tool := range tools {
		item.Toolchains = append(item.Toolchains, tool)
	}
	slices.Sort(item.Toolchains)
	origin := discoveryGit(dir, "config", "--get", "remote.origin.url")
	if strings.Contains(origin, "://") || strings.Contains(origin, "@") {
		origin = remoteUser.ReplaceAllString(origin, "")
		origin = strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(strings.Replace(origin, ":", "/", 1), "/"), ".git"))
	} else if !strings.Contains(origin, ":") {
		origin = dir
	}
	return item, origin, true
}
