package providers

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestAWSSetupDoesNotInstallWithoutAnExplicitStart(t *testing.T) {
	h, provider, ec2 := awsWithInstances(t, 2)
	reports := make(chan AWSSetupUpdate, 8)
	h.providers.hooks.OwnerOf = func(string) string { return "alex" }
	h.providers.hooks.AWSSetup = func(_, _ string, report *AWSSetupUpdate) (string, error) {
		reports <- *report
		return "", nil
	}
	ask := wire.MachineAWSSetupRequest{Provider: wire.ProviderID(provider), InstanceId: ec2ID(1), Generation: 1}
	if _, err := h.providers.InstallAWS(&wire.MachineInstall{Aws: &ask}, "alex"); err != nil {
		t.Fatal(err)
	}
	awaitAWSReport(t, reports, "start_required")
	if len(ec2.asked("aws_power")) != 0 || len(ec2.asked("aws_install")) != 0 {
		t.Fatal("set-up changed a stopped instance without approval")
	}
}

func TestAWSSetupCancellationFencesTheInstallAfterSSH(t *testing.T) {
	h, provider, _ := awsWithInstances(t, 1)
	reports := make(chan AWSSetupUpdate, 8)
	h.providers.hooks.OwnerOf = func(string) string { return "alex" }
	h.providers.hooks.AWSSetup = func(_, _ string, report *AWSSetupUpdate) (string, error) {
		reports <- *report
		return "", nil
	}
	ssh := make(chan struct{})
	release := make(chan struct{})
	shimAWSSetupCarrier(h, func(call string) (wire.ProviderCarried, bool) {
		if call == "aws_ssh" {
			close(ssh)
			<-release
			return wire.ProviderCarried{Result: rawOf(awsconnect.SetupResult{KnownHosts: "checked", Destination: "ec2-user@203.0.113.9"})}, true
		}
		return wire.ProviderCarried{}, false
	})
	ask := wire.MachineAWSSetupRequest{Provider: wire.ProviderID(provider), InstanceId: ec2ID(0), Generation: 1}
	out, err := h.providers.InstallAWS(&wire.MachineInstall{Aws: &ask}, "alex")
	if err != nil {
		t.Fatal(err)
	}
	defer close(release)
	select {
	case <-ssh:
	case <-time.After(5 * time.Second):
		t.Fatal("carrier did not check SSH")
	}
	id := string(deref(out.Host))
	repeated, err := h.providers.InstallAWS(&wire.MachineInstall{Aws: &ask}, "alex")
	if err != nil || repeated.Host == nil || *repeated.Host != *out.Host {
		t.Fatalf("duplicate: %v %+v", err, repeated)
	}
	if _, err := h.providers.CancelAWSSetup(&wire.MachineCancelSetup{Aws: ask, SetupId: id}, "alex"); err != nil {
		t.Fatal(err)
	}
	r, err := h.providers.guidedAWSRecord(provider)
	if err != nil {
		t.Fatal(err)
	}
	key := awsLinkKey("alex", awsTuple(r.AWS, ask.InstanceId))
	link, _, err := readAWSLink(h.store, key)
	if err != nil || !link.Cancelled || h.providers.AllowsAWSJoin(&wire.MachineAWSSetup{Provider: ask.Provider,
		OperationId: id, InstanceId: ask.InstanceId, Generation: 1}, "alex") {
		t.Fatalf("cancel did not fence the reservation: %+v %v", link, err)
	}
}

func TestAWSSetupReportsCarrierInstallFailure(t *testing.T) {
	h, provider, _ := awsWithInstances(t, 1)
	reports := make(chan AWSSetupUpdate, 8)
	h.providers.hooks.OwnerOf = func(string) string { return "alex" }
	h.providers.hooks.AWSSetup = func(_, _ string, report *AWSSetupUpdate) (string, error) {
		reports <- *report
		if report.JoinCode {
			return "test-code", nil
		}
		return "", nil
	}
	shimAWSSetupCarrier(h, func(call string) (wire.ProviderCarried, bool) {
		switch call {
		case "aws_ssh":
			return wire.ProviderCarried{Result: rawOf(awsconnect.SetupResult{KnownHosts: "checked", Destination: "ec2-user@203.0.113.9"})}, true
		case "aws_install":
			return wire.ProviderCarried{Result: rawOf(awsconnect.SetupResult{Code: "install_failed", Problem: "The installer exited."})}, true
		}
		return wire.ProviderCarried{}, false
	})
	ask := wire.MachineAWSSetupRequest{Provider: wire.ProviderID(provider), InstanceId: ec2ID(0), Generation: 1}
	if _, err := h.providers.InstallAWS(&wire.MachineInstall{Aws: &ask}, "alex"); err != nil {
		t.Fatal(err)
	}
	got := awaitAWSReport(t, reports, "install_failed")
	if got.Step != wire.MachineSetupStepIDInstall || got.State != wire.MachineSetupStateFailed {
		t.Fatalf("install failure: %+v", got)
	}
}

func awaitAWSReport(t *testing.T, reports <-chan AWSSetupUpdate, reason string) AWSSetupUpdate {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		select {
		case got := <-reports:
			if got.Reason == reason {
				return got
			}
		case <-ctx.Done():
			t.Fatalf("no set-up report with reason %s", reason)
		}
	}
}

func shimAWSSetupCarrier(h *harness, handle func(string) (wire.ProviderCarried, bool)) {
	h.router.mu.Lock()
	defer h.router.mu.Unlock()
	before := h.router.asking
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		if method == wire.CallProvidersCarry.Name {
			var ask wire.ProviderCarry
			if json.Unmarshal(params, &ask) == nil {
				if result, ok := handle(ask.Call); ok {
					return rawOf(result)
				}
			}
		}
		return before(host, method, params)
	}
}
