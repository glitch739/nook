package collab

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"regexp"
)

// maxAwareness bounds one presence frame; a real one (name, color,
// cursor) is a few hundred bytes.
const maxAwareness = 16 << 10

// awarenessEntry is one client's state in a y-protocols awareness update:
// varUint count, then per entry varUint clientID, varUint clock and the
// state as a varString of JSON ("null" when the client left).
type awarenessEntry struct {
	client, clock uint64
	state         []byte
}

var errBadAwareness = errors.New("collab: malformed awareness update")

func decodeAwareness(b []byte) ([]awarenessEntry, error) {
	n, b, err := readUvarint(b)
	if err != nil || n > 1024 {
		return nil, errBadAwareness
	}
	out := make([]awarenessEntry, 0, n)
	for range n {
		var e awarenessEntry
		var size uint64
		if e.client, b, err = readUvarint(b); err != nil {
			return nil, err
		}
		if e.clock, b, err = readUvarint(b); err != nil {
			return nil, err
		}
		if size, b, err = readUvarint(b); err != nil || size > uint64(len(b)) {
			return nil, errBadAwareness
		}
		e.state, b = b[:size], b[size:]
		out = append(out, e)
	}
	return out, nil
}

func encodeAwareness(entries []awarenessEntry) []byte {
	b := binary.AppendUvarint(nil, uint64(len(entries)))
	for _, e := range entries {
		b = binary.AppendUvarint(b, e.client)
		b = binary.AppendUvarint(b, e.clock)
		b = binary.AppendUvarint(b, uint64(len(e.state)))
		b = append(b, e.state...)
	}
	return b
}

func readUvarint(b []byte) (uint64, []byte, error) {
	v, n := binary.Uvarint(b)
	if n <= 0 {
		return 0, nil, errBadAwareness
	}
	return v, b[n:], nil
}

var cssColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// sanitizeAwareness keeps only the sender's own client entry and stamps
// it with the name the server knows, so nobody can show a cursor under
// someone else's name or clear other people's presence. The first
// client ID a connection announces becomes its own. Returns nil when
// nothing is left to relay.
func (c *conn) sanitizeAwareness(update []byte) []byte {
	if len(update) > maxAwareness {
		return nil
	}
	entries, err := decodeAwareness(update)
	if err != nil {
		return nil
	}
	var keep []awarenessEntry
	for _, e := range entries {
		if !c.hasClient && string(e.state) != "null" {
			c.client, c.hasClient = e.client, true
		}
		if !c.hasClient || e.client != c.client {
			continue
		}
		if string(e.state) != "null" {
			state := map[string]json.RawMessage{}
			if json.Unmarshal(e.state, &state) != nil {
				continue
			}
			var claimed struct {
				Color string `json:"color"`
			}
			_ = json.Unmarshal(state["user"], &claimed)
			if !cssColor.MatchString(claimed.Color) {
				claimed.Color = "#337ea9"
			}
			state["user"], _ = json.Marshal(map[string]string{"name": c.name, "color": claimed.Color})
			e.state, _ = json.Marshal(state)
		}
		keep = append(keep, e)
	}
	if len(keep) == 0 {
		return nil
	}
	return encodeAwareness(keep)
}
