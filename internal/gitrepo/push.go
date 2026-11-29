package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PushTarget freezes the configured destination and the checked-out commit shown
// by Status. Pass it back unchanged to Push; internal validation also uses the
// effective URL, which is never displayed because it may contain credentials.
type PushTarget struct {
	Remote, Ref                 string
	branch, head, tracking, url string
}

// Label identifies the destination without exposing the URL or terminal controls.
func (p PushTarget) Label() string {
	return Safe(p.Remote + "/" + strings.TrimPrefix(p.Ref, "refs/heads/"))
}

func (r *Repository) pushTarget(ctx context.Context, branch string) (PushTarget, error) {
	if !strings.HasPrefix(branch, "refs/heads/") {
		return PushTarget{}, errors.New("Push requires an attached, committed branch.")
	}
	key := "branch." + strings.TrimPrefix(branch, "refs/heads/")
	remotes, err := r.config(ctx, key+".remote")
	if err != nil {
		return PushTarget{}, err
	}
	refs, err := r.config(ctx, key+".merge")
	if err != nil {
		return PushTarget{}, err
	}
	if len(remotes) != 1 || remotes[0] == "" || remotes[0] == "." ||
		len(refs) != 1 || !strings.HasPrefix(refs[0], "refs/heads/") {
		return PushTarget{}, errors.New("Push requires one configured upstream branch on a named remote. Set the upstream outside Gitbuddy.")
	}
	target := PushTarget{Remote: remotes[0], Ref: refs[0], branch: branch}
	// `git -c name=value` cannot address config keys containing '='.
	if strings.Contains(target.Remote, "=") {
		return PushTarget{}, errors.New("Push requires a remote name without '='. Rename the remote outside Gitbuddy.")
	}
	prefix := "refs/remotes/" + target.Remote + "/"
	for _, ref := range []string{target.Ref, prefix + "branch"} {
		if _, err := r.git(ctx, "", "check-ref-format", ref); err != nil {
			return PushTarget{}, errors.New("Push requires a valid named remote and upstream branch ref.")
		}
	}
	url, err := r.git(ctx, "", "remote", "get-url", "--push", "--all", "--", target.Remote)
	if err != nil || strings.Count(url, "\n") != 1 || strings.TrimSpace(url) == "" {
		return PushTarget{}, fmt.Errorf("Push to %s requires a named remote with exactly one push URL.", target.Label())
	}
	target.url = url
	row, err := r.git(ctx, "", "--no-replace-objects", "for-each-ref",
		"--format=%(refname)%09%(objectname)%09%(objecttype)%09%(symref)%09%(upstream)", "--", branch)
	if err != nil {
		return PushTarget{}, err
	}
	parts := strings.Split(strings.TrimSuffix(row, "\n"), "\t")
	if len(parts) != 5 || parts[0] != branch || validateSHA(parts[1]) != nil || parts[2] != "commit" || parts[3] != "" {
		return PushTarget{}, errors.New("Push requires an attached, committed branch.")
	}
	target.head, target.tracking = parts[1], parts[4]
	// Git can update the upstream's local tracking ref as a side effect.
	// Do not let a custom fetch mapping or symbolic ref write another ref.
	if target.tracking != "" {
		_, code, err := execute(ctx, r.root, nil, "", "symbolic-ref", "--quiet", "--no-recurse", target.tracking)
		if err != nil {
			return PushTarget{}, err
		}
		if !strings.HasPrefix(target.tracking, prefix) || code != 1 {
			return PushTarget{}, fmt.Errorf("Push to %s refused: review the remote’s local tracking ref and fetch mapping outside Gitbuddy.", target.Label())
		}
	}
	return target, nil
}

// Push sends only the checked-out commit to its configured upstream branch,
// without force. As with other mutations, preflight is not an external Git lock.
func (r *Repository) Push(ctx context.Context, selected PushTarget) error {
	operation, err := r.operation(ctx)
	if err != nil {
		return err
	}
	if operation != "" {
		return fmt.Errorf("Cannot push during %s. Finish that operation outside Gitbuddy.", operation)
	}
	branch, code, err := execute(ctx, r.root, nil, "", "symbolic-ref", "--quiet", "--no-recurse", "HEAD")
	if err != nil {
		return err
	}
	if code != 0 {
		return errors.New("Push requires an attached, committed branch.")
	}
	target, err := r.pushTarget(ctx, strings.TrimSuffix(branch, "\n"))
	if err != nil {
		return err
	}
	if selected != target {
		return errors.New("The branch, commit or upstream changed. Refresh the repository before pushing.")
	}
	env, err := r.mutationEnvironment(ctx)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	// Explicitly neutralize config that could add refs, submodule pushes, or
	// server-specific options. Use an object expression rather than HEAD or a
	// ref name: a concurrent checkout or ref update cannot change the source.
	out, code, err := execute(bounded, r.root, env, "", "--no-replace-objects",
		"-c", "remote."+target.Remote+".mirror=false", "-c", "push.pushOption=",
		"push", "--porcelain", "--no-force", "--no-follow-tags", "--recurse-submodules=no",
		"--", target.Remote, target.head+"^{commit}:"+target.Ref)
	if err != nil {
		if errors.Is(bounded.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return fmt.Errorf("Push to %s timed out. Check the remote branch before retrying.", target.Label())
		}
		return err
	}
	if code != 0 {
		// Only classify Git's porcelain status for this ref; never surface the
		// remote URL, hook output or server-provided text as a diagnostic.
		for _, line := range strings.Split(out, "\n") {
			flag, rest, _ := strings.Cut(line, "\t")
			refspec, summary, _ := strings.Cut(rest, "\t")
			_, destination, _ := strings.Cut(refspec, ":")
			if flag == "!" && destination == target.Ref &&
				(summary == "[rejected] (non-fast-forward)" || summary == "[rejected] (fetch first)") {
				return fmt.Errorf("Push to %s refused: the remote is ahead or has diverged. Fetch and integrate its changes before retrying.", target.Label())
			}
		}
		return fmt.Errorf("Push to %s failed (exit %d). Check remote access, branch protection and connectivity with Git. No force was requested.", target.Label(), code)
	}
	return nil
}
