package main

import (
	"bytes"
	"encoding/json"
)

// Public tasks keep their JSON representation and size limit. Seal the
// entire snapshot for private links: fallback titles can repeat credentials.
// Never fall back to plaintext when Windows cannot protect the snapshot.
const protectedTaskHeader = "YQ-task-v1\x00"
const maxCheckpointBytes = maxTaskBytes + 4096

func (t task) checkpoint() ([]byte, error) {
	raw, err := boundedJSON(t, maxTaskBytes)
	if err != nil {
		return nil, err
	}
	for _, link := range t.URLs {
		u := webURL(link)
		if u != nil && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !sensitiveMediaPath(u.Path) {
			continue
		}
		defer clear(raw)
		blob, err := protectUserData(raw, false, maxCheckpointBytes-len(protectedTaskHeader))
		if err != nil {
			return nil, err
		}
		return append([]byte(protectedTaskHeader), blob...), nil
	}
	return raw, nil
}

func decodeCheckpoint(data []byte, t *task) error {
	if blob, ok := bytes.CutPrefix(data, []byte(protectedTaskHeader)); ok {
		raw, err := protectUserData(blob, true, maxCheckpointBytes-len(protectedTaskHeader))
		if err != nil {
			return err
		}
		defer clear(raw)
		data = raw
	}
	if len(data) > maxTaskBytes {
		return errPendingRead
	}
	return json.Unmarshal(data, t)
}
