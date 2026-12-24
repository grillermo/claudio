package usage

import (
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

// agyCall is what one gen_metadata blob says about one model call. The field numbers are
// inferred from agy's behaviour (docs/superpowers/specs/2026-12-23-task-run-statistics-design.md
// §3.3), not from a spec: m is field 1 of the blob; m.4.2 uncached input, m.4.3 output,
// m.4.5 cache read, m.9.10.1 context in use, m.9.10.4 the context window, m.19 the model id.
type agyCall struct {
	model     string
	in, out   int64
	cacheRead int64
	peak      int64
	window    int64
}

// agyUnknownModel stands in for the model of a call that names none.
const agyUnknownModel = "unknown"

// decodeAgyCall returns false for a blob that does not decode or carries no usage message.
func decodeAgyCall(blob []byte) (agyCall, bool) {
	var c agyCall
	m, ok := fieldBytes(blob, 1)
	if !ok {
		return c, false
	}
	usage, ok := fieldBytes(m, 4)
	if !ok {
		return c, false
	}
	in, okIn := fieldVarint(usage, 2)
	out, okOut := fieldVarint(usage, 3)
	if !okIn && !okOut {
		return c, false
	}
	c.in, c.out = int64(in), int64(out)
	if v, ok := fieldVarint(usage, 5); ok {
		c.cacheRead = int64(v)
	}
	if ctxMsg, ok := fieldBytes(m, 9); ok {
		if limit, ok := fieldBytes(ctxMsg, 10); ok {
			if v, ok := fieldVarint(limit, 1); ok {
				c.peak = int64(v)
			}
			if v, ok := fieldVarint(limit, 4); ok {
				c.window = int64(v)
			}
		}
	}
	c.model = agyUnknownModel
	if name, ok := fieldBytes(m, 19); ok && len(name) > 0 {
		c.model = string(name)
	}
	return c, true
}

// fieldBytes returns the first length-delimited field num of msg. ok is false when it is
// absent or msg does not decode up to it.
func fieldBytes(msg []byte, num protowire.Number) ([]byte, bool) {
	for len(msg) > 0 {
		n, typ, tagLen := protowire.ConsumeTag(msg)
		if tagLen < 0 {
			return nil, false
		}
		msg = msg[tagLen:]
		valLen := protowire.ConsumeFieldValue(n, typ, msg)
		if valLen < 0 {
			return nil, false
		}
		if n == num && typ == protowire.BytesType {
			v, _ := protowire.ConsumeBytes(msg)
			return v, true
		}
		msg = msg[valLen:]
	}
	return nil, false
}

// fieldVarint returns the first varint field num of msg.
func fieldVarint(msg []byte, num protowire.Number) (uint64, bool) {
	for len(msg) > 0 {
		n, typ, tagLen := protowire.ConsumeTag(msg)
		if tagLen < 0 {
			return 0, false
		}
		msg = msg[tagLen:]
		valLen := protowire.ConsumeFieldValue(n, typ, msg)
		if valLen < 0 {
			return 0, false
		}
		if n == num && typ == protowire.VarintType {
			v, _ := protowire.ConsumeVarint(msg)
			return v, true
		}
		msg = msg[valLen:]
	}
	return 0, false
}

var agyEfforts = []string{"none", "low", "medium", "high", "xhigh", "max"}

// effortFromModel returns the effort an agy model id ends with ("claude-sonnet-5-5-medium" ->
// "medium"), or "" when it has no such suffix. agy writes no effort field of its own.
func effortFromModel(model string) string {
	i := strings.LastIndex(model, "-")
	if i < 0 {
		return ""
	}
	if suffix := model[i+1:]; slices.Contains(agyEfforts, suffix) {
		return suffix
	}
	return ""
}
