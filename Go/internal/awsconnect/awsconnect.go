// Package awsconnect connects an AWS account's EC2 instances as a guided machine provider
// (#9950, epic #7792), on the machine that carries the provider. The carrier takes a
// customer-owned target role with a per-connection external ID: from its own EC2 instance
// profile through IMDSv2, or from a dedicated IAM user whose key is kept here. It asks AWS
// for 15-minute sessions limited by a session policy, renews them here, and keeps them in
// memory only. It never uses an ambient default credential chain: no environment, shared
// files or SSO. The control plane only routes and keeps who the connection is for
// (Principle 6).
//
// It uses the official AWS SDK for Go v2 (Apache-2.0): STS and EC2 clients, the IMDS client
// and the instance-role credential provider, with their signing and retries. The session's
// keys go to the aws-ec2-api preset as AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and
// AWS_SESSION_TOKEN, laid over the provider's values for one call, so the manual preset and
// its pasted keys do not change.
package awsconnect

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/workspacecommands"
)

// Preset is the command provider's preset a guided AWS EC2 provider uses.
const Preset = "aws-ec2-api"

// ConnectionSecret holds the connection (Connection, as JSON) in the carrier's secret store.
const ConnectionSecret = "AWS_CONNECTION" //nolint:gosec // G101: a secret's name, not a credential

// The secrets the aws-ec2-api preset signs with.
const (
	KeySecret     = workspacecommands.AWSKeySecret
	SecretSecret  = workspacecommands.AWSSecretSecret
	SessionSecret = workspacecommands.AWSSessionSecret
)

// Partition is the only AWS partition the MVP uses: commercial AWS.
const Partition = "aws"

// The sources a carrier takes the role with (wire ProviderAWSSourceMode).
const (
	SourceInstanceProfile = "instance_profile"
	SourceIAMUser         = "iam_user"
)

// The reasons a client can act on (wire ProviderAWSAttempt.reason, ProviderCarried.code).
const (
	TrustDenied     = "trust_denied"
	SourceInvalid   = "source_invalid"
	AccountMismatch = "account_mismatch"
	NeedsPermission = "needs_permission"
	Unreachable     = "unreachable"
	Expired         = "expired"
	Disconnected    = "disconnected"
)

// The states of a connected provider (wire ProviderAWS.state).
const (
	StateConnected       = "connected"
	StateCarrierOffline  = "carrier_offline"
	StateUnreachable     = "unreachable"
	StateNeedsPermission = "needs_permission"
	StateDisconnected    = "disconnected"
)

// The steps of a check (wire ProviderAWSCheck.name) and how each went.
const (
	StepSourceIdentity  = "source_identity"
	StepAssumeRole      = "assume_role"
	StepSessionIdentity = "session_identity"
	StepDescribe        = "describe"
	StepStartDryRun     = "start_dry_run"
	StepStopDryRun      = "stop_dry_run"

	Passed  = "passed"
	Failed  = "failed"
	Skipped = "skipped"
)

// The capabilities a check shows (wire ProviderAWS.capabilities).
const (
	CanList  = "list"
	CanStart = "start"
	CanStop  = "stop"
)

// Failure is a step that failed for a reason a client can act on.
type Failure struct {
	Code  string
	Words string
}

func (f *Failure) Error() string { return f.Words }

func failure(code, format string, args ...any) *Failure {
	return &Failure{Code: code, Words: fmt.Sprintf(format, args...)}
}

// Scope is what a guided provider selects: one account, region and tag selector.
type Scope struct {
	Account  string `json:"account"`
	Region   string `json:"region"`
	TagKey   string `json:"tagKey"`
	TagValue string `json:"tagValue,omitempty"`
}

var (
	accountPattern = regexp.MustCompile(`^[0-9]{12}$`)
	regionPattern  = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]{1,2}$`)
	// An IAM role ARN in the commercial partition: account and the role's path and name.
	roleARNPattern = regexp.MustCompile(`^arn:aws:iam::([0-9]{12}):role/([\w+=,.@/-]{1,512})$`)
	tagKeyPattern  = regexp.MustCompile(`^[\p{L}\p{Z}\p{N}_.:/=+\-@]{1,128}$`)
	keyIDPattern   = regexp.MustCompile(`^(AKIA|ASIA)[A-Z0-9]{12,124}$`)
)

// Check says why the scope is not one a guided provider can select, or nil.
func (s *Scope) Check() error {
	switch {
	case !accountPattern.MatchString(s.Account):
		return errors.New("the AWS account ID is 12 digits")
	case !regionPattern.MatchString(s.Region):
		return errors.New("the region is a name such as us-east-1")
	case !tagKeyPattern.MatchString(s.TagKey) || strings.HasPrefix(strings.ToLower(s.TagKey), "aws:"):
		return errors.New("the tag key is 1 to 128 letters, digits, spaces or the marks _.:/=+-@, not starting with aws")
	case len(s.TagValue) > 256:
		return errors.New("the tag value is at most 256 characters")
	}
	return nil
}

// RoleARN reads a target role ARN: its account and role name, or why not.
func RoleARN(arn string) (account, name string, err error) {
	m := roleARNPattern.FindStringSubmatch(strings.TrimSpace(arn))
	if m == nil {
		return "", "", errors.New("a role ARN is arn:aws:iam::<account>:role/<name>")
	}
	parts := strings.Split(m[2], "/")
	return m[1], parts[len(parts)-1], nil
}

// RoleName is the expected name of a scope's target role.
func RoleName(s *Scope) string { return "AgentLoopsEC2-" + s.Region }

// policy is an IAM policy document.
type policy struct {
	Version   string      `json:"Version"`
	Statement []statement `json:"Statement"`
}

type statement struct {
	Sid       string         `json:"Sid,omitempty"`
	Effect    string         `json:"Effect"`
	Principal map[string]any `json:"Principal,omitempty"`
	Action    any            `json:"Action"`
	Resource  any            `json:"Resource,omitempty"`
	Condition map[string]any `json:"Condition,omitempty"`
}

func policyJSON(p policy) string {
	data, _ := json.MarshalIndent(p, "", "  ") //nolint:errcheck // a policy of strings and maps always encodes
	return string(data)
}

// PermissionsPolicy is the target role's permissions for a scope, and its session policy:
// DescribeInstances in the region (AWS cannot limit it to tagged instances, so the carrier
// filters), Start and Stop only on instances with the tag. Nothing else.
func PermissionsPolicy(s *Scope) string {
	region := map[string]any{"aws:RequestedRegion": s.Region}
	tagged := map[string]any{"StringEquals": region}
	if s.TagValue != "" {
		tagged["StringEquals"] = map[string]any{"aws:RequestedRegion": s.Region, "aws:ResourceTag/" + s.TagKey: s.TagValue}
	} else {
		tagged["Null"] = map[string]any{"aws:ResourceTag/" + s.TagKey: "false"}
	}
	return policyJSON(policy{Version: "2012-10-17", Statement: []statement{
		{Sid: "ListInstances", Effect: "Allow", Action: "ec2:DescribeInstances", Resource: "*",
			Condition: map[string]any{"StringEquals": region}},
		{Sid: "StartStopTaggedInstances", Effect: "Allow", Action: []string{"ec2:StartInstances", "ec2:StopInstances"},
			Resource:  fmt.Sprintf("arn:aws:ec2:%s:%s:instance/*", s.Region, s.Account), Condition: tagged},
	}})
}

// TrustPolicy is the target role's trust: the exact source principal, with the external ID.
func TrustPolicy(sourcePrincipal, externalID string) string {
	return policyJSON(policy{Version: "2012-10-17", Statement: []statement{{
		Effect: "Allow", Principal: map[string]any{"AWS": sourcePrincipal}, Action: "sts:AssumeRole",
		Condition: map[string]any{"StringEquals": map[string]any{"sts:ExternalId": externalID}},
	}}})
}

// SourcePolicy is the source role's or IAM user's only right: to take the target role.
func SourcePolicy(s *Scope) string {
	return policyJSON(policy{Version: "2012-10-17", Statement: []statement{{
		Effect: "Allow", Action: "sts:AssumeRole",
		Resource: fmt.Sprintf("arn:aws:iam::%s:role/%s", s.Account, RoleName(s)),
	}}})
}

// ConsoleURL is the official IAM Console page for roles: no state, no credential.
const ConsoleURL = "https://console.aws.amazon.com/iam/home#/roles"

// RevokeSessionsURL is AWS's page on revoking a role's sessions, for an urgent cut-off.
const RevokeSessionsURL = "https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles_use_revoke-sessions.html"

// SourceRoleARN is the role ARN of an instance profile's assumed-role session ARN
// (arn:aws:sts::<account>:assumed-role/<role>/<session>), which a trust policy names.
func SourceRoleARN(callerARN string) (string, bool) {
	rest, ok := strings.CutPrefix(callerARN, "arn:aws:sts::")
	if !ok {
		return "", false
	}
	account, rest, ok := strings.Cut(rest, ":assumed-role/")
	if !ok || !accountPattern.MatchString(account) {
		return "", false
	}
	role, _, ok := strings.Cut(rest, "/")
	if !ok || role == "" {
		return "", false
	}
	return "arn:aws:iam::" + account + ":role/" + role, true
}

// IAMUserARN says an ARN is an IAM user's.
func IAMUserARN(arn string) bool {
	return strings.HasPrefix(arn, "arn:aws:iam::") && strings.Contains(arn, ":user/")
}
