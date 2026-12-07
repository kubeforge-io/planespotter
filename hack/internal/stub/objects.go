package stub

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"
)

// Health is the condition state loadgen writes on an object.
type Health int

const (
	Healthy   Health = iota // Ready=True, Synced=True
	SyncError               // Synced=False, Ready=False
	NotReady                // Synced=True, Ready=False
)

const (
	LabelComposite = "crossplane.io/composite"
	LabelClaimName = "crossplane.io/claim-name"
	LabelClaimNS   = "crossplane.io/claim-namespace"
	AnnExternal    = "crossplane.io/external-name"
	AnnResource    = "crossplane.io/composition-resource-name"
)

const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func randString(r *rand.Rand, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

// UUID returns a random UUID-shaped string.
func UUID(r *rand.Rand) string {
	const hex = "0123456789abcdef"
	b := make([]byte, 36)
	for i := range b {
		switch i {
		case 8, 13, 18, 23:
			b[i] = '-'
		default:
			b[i] = hex[r.Intn(16)]
		}
	}
	return string(b)
}

// MRSize draws a target serialized size for a full managed resource. The
// handoff puts full upjet MRs at 10-50 KB; the draw is log-normal with a
// median near 16 KB, clipped to that range.
func MRSize(r *rand.Rand) int {
	v := math.Exp(math.Log(16000) + 0.45*r.NormFloat64())
	return int(math.Min(50000, math.Max(10000, v)))
}

// Payload builds a nested map whose JSON encoding is roughly target bytes. It
// mixes scalars, nested blocks and lists, like an upjet forProvider block.
func Payload(r *rand.Rand, target int) map[string]any {
	out := map[string]any{}
	size := 2
	for i := 0; size < target; i++ {
		key := fmt.Sprintf("%s%03d", fieldNames[r.Intn(len(fieldNames))], i)
		var val any
		switch r.Intn(10) {
		case 0, 1:
			block := map[string]any{}
			for j := 0; j < 3+r.Intn(6); j++ {
				block[fieldNames[r.Intn(len(fieldNames))]+fmt.Sprint(j)] = randString(r, 8+r.Intn(40))
			}
			val = []any{block}
		case 2:
			var list []any
			for j := 0; j < 2+r.Intn(5); j++ {
				list = append(list, randString(r, 10+r.Intn(30)))
			}
			val = list
		case 3:
			val = r.Intn(2) == 0
		case 4:
			val = int64(r.Intn(100000))
		default:
			val = randString(r, 8+r.Intn(56))
		}
		out[key] = val
		size += len(key) + 4 + approxSize(val)
	}
	return out
}

func approxSize(v any) int {
	switch t := v.(type) {
	case string:
		return len(t) + 2
	case []any:
		n := 2
		for _, e := range t {
			n += approxSize(e) + 1
		}
		return n
	case map[string]any:
		n := 2
		for k, e := range t {
			n += len(k) + 4 + approxSize(e)
		}
		return n
	default:
		return 6
	}
}

var fieldNames = []string{"name", "region", "tags", "subnetId", "vpcId", "arn", "policy", "kmsKeyId", "size", "tier",
	"sku", "location", "resourceGroupName", "identity", "networkProfile", "storageProfile", "enabled", "version",
	"endpoint", "accessConfig", "lifecycleRule", "encryption", "logging", "replication", "timeouts"}

// Conditions renders the status.conditions for a health state. Messages
// carry UUIDs, ARNs and timestamps, so error clustering has something to strip.
func Conditions(r *rand.Rand, h Health, errClass int, now time.Time) []any {
	ts := now.UTC().Format(time.RFC3339)
	cond := func(typ, status, reason, msg string) map[string]any {
		c := map[string]any{"type": typ, "status": status, "reason": reason, "lastTransitionTime": ts}
		if msg != "" {
			c["message"] = msg
		}
		return c
	}
	switch h {
	case SyncError:
		return []any{
			cond("Synced", "False", "ReconcileError", ErrorMessage(r, errClass, now)),
			cond("Ready", "False", "Creating", ""),
		}
	case NotReady:
		return []any{
			cond("Synced", "True", "ReconcileSuccess", ""),
			cond("Ready", "False", "Unavailable", ""),
		}
	default:
		return []any{
			cond("Synced", "True", "ReconcileSuccess", ""),
			cond("Ready", "True", "Available", ""),
		}
	}
}

// ErrorClasses is the number of distinct error templates.
const ErrorClasses = 6

// ErrorMessage renders one of a fixed set of provider error templates with
// fresh identifiers in it.
func ErrorMessage(r *rand.Rand, class int, now time.Time) string {
	switch class % ErrorClasses {
	case 0:
		return fmt.Sprintf("observe failed: cannot run refresh: refresh failed: authorization failed: AuthorizationFailed: "+
			"The client '%s' with object id '%s' does not have authorization to perform action "+
			"'Microsoft.Network/virtualNetworks/read' over scope '/subscriptions/%s/resourceGroups/rg-%d/providers/"+
			"Microsoft.Network/virtualNetworks/vnet-%s' or the scope is invalid.", UUID(r), UUID(r), UUID(r), r.Intn(500), randString(r, 6))
	case 1:
		return fmt.Sprintf("create failed: async create failed: failed to create the resource: [{0 creating EC2 Instance: "+
			"operation error EC2: RunInstances, https response error StatusCode: 500, RequestID: %s, api error "+
			"InsufficientInstanceCapacity: We currently do not have sufficient m6i.2xlarge capacity in the Availability "+
			"Zone you requested (eu-west-1%c).  []}]", UUID(r), 'a'+rune(r.Intn(3)))
	case 2:
		return "cannot resolve references: mg.Spec.ForProvider.SubnetID: referenced field was empty (referenced resource may not yet be ready)"
	case 3:
		return `connect failed: cannot get terraform setup: cannot get referenced ProviderConfig: ProviderConfig.aws.upbound.io "default" not found`
	case 4:
		return fmt.Sprintf("create failed: cannot create Bucket: operation error S3: CreateBucket, https response error "+
			"StatusCode: 403, RequestID: %s, HostID: %s, api error AccessDenied: User: arn:aws:sts::%012d:assumed-role/"+
			"crossplane-provider-aws/%s is not authorized to perform: s3:CreateBucket on resource: "+
			"\"arn:aws:s3:::bucket-%s\"", strings.ToUpper(randString(r, 16)), randString(r, 40), r.Int63n(1e12), UUID(r), randString(r, 10))
	default:
		return fmt.Sprintf("observe failed: cannot run refresh: googleapi: Error 429: Quota exceeded for quota metric "+
			"'Read requests' and limit 'Read requests per minute' of service 'compute.googleapis.com' for consumer "+
			"'project_number:%d' at %s, rateLimitExceeded", r.Int63n(1e12), now.UTC().Format(time.RFC3339Nano))
	}
}
