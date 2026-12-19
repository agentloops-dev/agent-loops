package agentsd

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// values is a provider's secrets kept here, with a guided AWS provider's current session
// laid over them (#9950): its provider server signs with the session, never with a key kept
// here.
func (c *carriedProviders) values(provider string) map[string]string {
	values := c.store.Values(provider)
	for k, v := range c.aws.Current(provider) {
		values[k] = v
	}
	return values
}

// connectAWS is providers/aws (#9950, providers.carry/11): start makes an attempt's external
// ID and finds the source; check takes an IAM user's key, or checks the role; keep makes a
// checked attempt the provider's connection; cancel drops it. A key, a session or an
// answer's body is never logged or sent back.
func (c *carriedProviders) connectAWS(request *wire.ProviderAWSCarry) wire.ProviderCarried {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	attempt := request.Attempt
	switch request.Op {
	case "start":
		scope := awsconnect.Scope{Account: deref(request.Account), Region: deref(request.Region), TagKey: deref(request.TagKey),
			TagValue: deref(request.TagValue)}
		started, err := c.aws.Start(ctx, attempt, scope)
		if err != nil {
			return carriedFailure(err)
		}
		log.Printf("providers: started an AWS connection %s in %s with %s", attempt, scope.Region, started.Mode)
		out := wire.ProviderAWSCarried{SourceMode: new(wire.ProviderAWSSourceMode(started.Mode)),
			SourcePrincipal: optionalString(started.SourcePrincipal), ExternalId: optionalString(started.ExternalID)}
		return carriedResult(out, nil)
	case "check":
		var checked awsconnect.Checked
		var err error
		if key := request.SourceKey; key != nil {
			checked, err = c.aws.GiveKey(ctx, attempt, key.AccessKeyId, key.SecretAccessKey)
			if err == nil && checked.Reason == "" && deref(request.RoleArn) != "" {
				checked, err = c.aws.Check(ctx, attempt, deref(request.RoleArn))
			}
		} else {
			checked, err = c.aws.Check(ctx, attempt, deref(request.RoleArn))
		}
		if err != nil {
			log.Printf("providers: the AWS connection %s was not checked: %v", attempt, err)
			return carriedFailure(err)
		}
		log.Printf("providers: checked the AWS connection %s: passed=%t %s", attempt, checked.Passed, checked.Reason)
		return carriedResult(awsCarried(&checked), nil)
	case "keep":
		provider := ""
		if request.Provider != nil {
			provider = string(*request.Provider)
		}
		if provider == "" {
			return carriedError("The control plane named no provider to keep the connection for.")
		}
		generation := 0
		if request.Generation != nil {
			generation = int(*request.Generation)
		}
		names, err := c.aws.Keep(provider, attempt, generation)
		if err != nil {
			return carriedFailure(err)
		}
		c.end(provider)
		log.Printf("providers: kept the AWS connection %s for %s, generation %d", attempt, provider, generation)
		return carriedResult(wire.ProviderAWSCarried{SecretNames: names}, nil)
	case "cancel":
		c.aws.Cancel(attempt)
		log.Printf("providers: cancelled the AWS connection %s", attempt)
		return carriedResult(wire.ProviderAWSCarried{}, nil)
	}
	return carriedError("No AWS connection step is called " + string(request.Op) + ".")
}

// awsCarried is a check as the control plane reads it.
func awsCarried(checked *awsconnect.Checked) wire.ProviderAWSCarried {
	passed := checked.Passed
	out := wire.ProviderAWSCarried{SourceMode: new(wire.ProviderAWSSourceMode(checked.Mode)),
		SourcePrincipal: optionalString(checked.SourcePrincipal), Account: optionalString(checked.Account),
		RoleArn: optionalString(checked.RoleARN), Capabilities: checked.Capabilities, Passed: &passed,
		Reason: optionalString(checked.Reason), Problem: optionalString(checked.Problem)}
	for _, s := range checked.Steps {
		out.Checks = append(out.Checks, wire.ProviderAWSCheck{Name: s.Name, State: s.State, Action: optionalString(s.Action),
			Detail: optionalString(s.Detail)})
	}
	return out
}

// awsAgain is a call tried once more after AWS said its session expired before its time
// (#9950): the session is renewed first. False when it is not tried again.
func (c *carriedProviders) awsAgain(request *wire.ProviderCarry, out wire.ProviderCarried) (wire.ProviderCarried, bool) {
	provider := string(request.Provider)
	if out.Error == nil || len(request.Secrets) > 0 || c.aws.Current(provider) == nil || !awsconnect.ExpiredSession(*out.Error) {
		return out, false
	}
	c.aws.Expire(provider)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	_, _, err := c.aws.Session(ctx, provider)
	cancel()
	if err != nil {
		return out, false
	}
	c.end(provider)
	return c.call(request), true
}

// awsCoded codes a guided AWS provider's refused call (#9950): the role may not do it, and
// the client names the policy action.
func awsCoded(out *wire.ProviderCarried, guided bool) {
	if guided && out.Error != nil && out.Code == nil && strings.Contains(*out.Error, " answered 403") {
		code := awsconnect.NeedsPermission
		out.Code = &code
	}
}

// carryAWS is providers/carry's aws_instances, aws_status and aws_power (#9951,
// providers.carry/12), their arguments in options: a page of the scope's tagged instances,
// the linked ones read by their IDs, and one Start or Stop after a read and a dry run. A
// key, a session or an answer's body is never logged or sent back.
func (c *carriedProviders) carryAWS(provider string, request *wire.ProviderCarry) wire.ProviderCarried {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	switch request.Call {
	case "aws_instances":
		var ask awsconnect.PageAsk
		if len(request.Options) > 0 && json.Unmarshal(request.Options, &ask) != nil {
			return carriedError("The AWS page asked for is not valid.")
		}
		page := c.aws.Instances(ctx, provider, ask)
		log.Printf("providers: aws_instances for %s: %d, more=%t %s", provider, len(page.Instances), page.Next != "", page.Code)
		return carriedResult(page, nil)
	case "aws_status":
		var ask awsconnect.StatusAsk
		if json.Unmarshal(request.Options, &ask) != nil {
			return carriedError("The AWS instances asked for are not valid.")
		}
		status := c.aws.Status(ctx, provider, ask.IDs)
		log.Printf("providers: aws_status for %s: %d shown, %d untagged, %d missing %s", provider, len(status.Instances),
			len(status.Untagged), len(status.Missing), status.Code)
		return carriedResult(status, nil)
	case "aws_power":
		var ask awsconnect.PowerAsk
		if json.Unmarshal(request.Options, &ask) != nil {
			return carriedError("The AWS change asked for is not valid.")
		}
		out := c.aws.Power(ctx, provider, ask)
		log.Printf("providers: aws_power %s %s for %s: %s sent=%t %s", ask.Action, ask.Instance, provider, out.Outcome, out.Sent, out.Code)
		return carriedResult(out, nil)
	}
	return carriedError("No AWS call is called " + request.Call + ".")
}
