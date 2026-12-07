package remote

import (
	"fmt"
	"strings"
)

func Select(remotes []Entry, id string) (Remote, error) {
	if id == "" {
		if len(remotes) == 1 {
			return remotes[0].Remote, nil
		}
		ids := make([]string, 0, len(remotes))
		for _, remote := range remotes {
			ids = append(ids, remote.ID)
		}
		return nil, fmt.Errorf("select a remote with --remote (%s)", strings.Join(ids, ", "))
	}
	for _, remote := range remotes {
		if remote.ID == id {
			return remote.Remote, nil
		}
	}
	return nil, fmt.Errorf("unknown remote %q", id)
}
