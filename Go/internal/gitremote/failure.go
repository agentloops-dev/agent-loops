package gitremote

import "strings"

// CloneFailure explains a Git clone or fetch failure.
func CloneFailure(r Remote, stderr string) string {
	low := strings.ToLower(stderr)
	where := r.Host + "/" + r.Path
	switch {
	case strings.Contains(low, "could not resolve host"):
		return "Could not reach " + r.Host + ". Check the address and the network."
	case strings.Contains(low, "repository not found"):
		return "There is no repository at " + where + ", or this server is not allowed to read it."
	case strings.Contains(low, "could not read username"), strings.Contains(low, "could not read password"), strings.Contains(low, "authentication failed"):
		return where + " needs a sign-in this server does not have."
	case strings.Contains(low, "permission denied (publickey)"):
		return r.Host + " did not accept this server's SSH key for " + where + "."
	case strings.Contains(low, "host key verification failed"):
		return r.Host + " is not a known SSH host on this server. Connect to it once with ssh, then try again."
	}
	for _, l := range strings.Split(stderr, "\n") {
		if m, ok := strings.CutPrefix(l, "fatal: "); ok {
			return "Could not clone " + where + ": " + m
		}
	}
	return "Could not clone " + where + "."
}
