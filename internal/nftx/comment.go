package nftx

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"equnix.asia/purwabaya/internal/model"
)

// nft rule comments are capped at 128 bytes by the kernel, so app metadata
// is packed as compact key=value pairs (";"-separated) rather than JSON.
// Only fields that can't be reliably reconstructed from the rule's own
// match/verdict expressions are carried here (id, created_at, and the
// type/proto/action/auto flags that can be ambiguous from rule shape
// alone); IPs and ports are always read back from the expressions.

func parseComment(c string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(c, ";") {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) == 2 {
			out[kv[0]] = kv[1]
		}
	}
	return out
}

var assignTypeCode = map[model.AssignmentType]string{
	model.TypeHostBlock:    "hb",
	model.TypeHostPassthru: "hp",
	model.TypePort:         "pt",
}

var assignTypeFromCode = map[string]model.AssignmentType{
	"hb": model.TypeHostBlock,
	"hp": model.TypeHostPassthru,
	"pt": model.TypePort,
}

func encodeAssignmentComment(id int32, ts time.Time, typ model.AssignmentType, proto string, userID int32) string {
	if proto == "" {
		proto = "-"
	}
	return fmt.Sprintf("id=%d;ts=%d;ty=%s;pr=%s;uid=%d", id, ts.Unix(), assignTypeCode[typ], proto, userID)
}

func decodeAssignmentComment(c string) (id int32, ts time.Time, typ model.AssignmentType, proto string, userID int32, ok bool) {
	kv := parseComment(c)
	idStr, hasID := kv["id"]
	tyCode, hasTy := kv["ty"]
	if !hasID || !hasTy {
		return 0, time.Time{}, "", "", 0, false
	}
	idVal, err := strconv.ParseInt(idStr, 10, 32)
	if err != nil {
		return 0, time.Time{}, "", "", 0, false
	}
	typ, hasTyp := assignTypeFromCode[tyCode]
	if !hasTyp {
		return 0, time.Time{}, "", "", 0, false
	}
	if tsStr, ok := kv["ts"]; ok {
		if unix, err := strconv.ParseInt(tsStr, 10, 64); err == nil {
			ts = time.Unix(unix, 0).UTC()
		}
	}
	proto = kv["pr"]
	if proto == "-" {
		proto = ""
	}
	if uidStr, ok := kv["uid"]; ok {
		if uidVal, err := strconv.ParseInt(uidStr, 10, 32); err == nil {
			userID = int32(uidVal)
		}
	}
	return int32(idVal), ts, typ, proto, userID, true
}

// Tags for rule kinds that don't need the richer dnat/ACL encodings above —
// SNAT/egress/rate-limit/accept rules only ever need to carry back one id
// (or, for rate-limit, one IP — it's per-public-IP, not per-assignment) to
// their owning assignment, purely so LoadHandles can find their handle by
// decoding the rule's own comment instead of matching on its match
// expressions. The fixed catchallComment marks the one always-last
// "ip daddr @managed_ips drop" rule.
const (
	tagSNAT      = "snat"
	tagEgress    = "eg"
	tagRateLimit = "rl"
	tagAccept    = "acc"
	tagSynLog    = "sl"
	tagFinLog    = "fl"

	catchallComment = "catchall"
)

func encodeTaggedComment(prefix string, id int32) string {
	return fmt.Sprintf("%s;id=%d", prefix, id)
}

func decodeTaggedComment(prefix, c string) (id int32, ok bool) {
	rest, ok := strings.CutPrefix(c, prefix+";id=")
	if !ok {
		return 0, false
	}
	idVal, err := strconv.ParseInt(rest, 10, 32)
	if err != nil {
		return 0, false
	}
	return int32(idVal), true
}

func encodeIPTaggedComment(prefix, ip string) string {
	return fmt.Sprintf("%s;ip=%s", prefix, ip)
}

func decodeIPTaggedComment(prefix, c string) (ip string, ok bool) {
	return strings.CutPrefix(c, prefix+";ip=")
}

func encodeACLComment(id int32, ts time.Time, action model.ACLAction, autoCreated bool) string {
	ax := "wl"
	if action == model.ACLBlacklist {
		ax = "bl"
	}
	ac := "0"
	if autoCreated {
		ac = "1"
	}
	return fmt.Sprintf("id=%d;ts=%d;ax=%s;ac=%s", id, ts.Unix(), ax, ac)
}

func decodeACLComment(c string) (id int32, ts time.Time, action model.ACLAction, autoCreated bool, ok bool) {
	kv := parseComment(c)
	idStr, hasID := kv["id"]
	axCode, hasAx := kv["ax"]
	if !hasID || !hasAx {
		return 0, time.Time{}, "", false, false
	}
	idVal, err := strconv.ParseInt(idStr, 10, 32)
	if err != nil {
		return 0, time.Time{}, "", false, false
	}
	switch axCode {
	case "wl":
		action = model.ACLWhitelist
	case "bl":
		action = model.ACLBlacklist
	default:
		return 0, time.Time{}, "", false, false
	}
	if tsStr, ok := kv["ts"]; ok {
		if unix, err := strconv.ParseInt(tsStr, 10, 64); err == nil {
			ts = time.Unix(unix, 0).UTC()
		}
	}
	autoCreated = kv["ac"] == "1"
	return int32(idVal), ts, action, autoCreated, true
}
