package controllink

import (
	"crypto/ecdh"
	"crypto/hpke"
	"fmt"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Client sealing (#3397, specs/3397-client-sealing): a person's client seals each of their
// own secrets with HPKE straight to each machine (and each client) that may hold it. The
// control plane keeps and sends the envelopes and never opens one. AgentsKit (Sealing.swift)
// makes the same associated data, byte for byte.

const (
	// UserSecretPurpose is HPKE's info a person's own secret is sealed under (#3397).
	UserSecretPurpose = "com.alexecollins.agents.usersecret.v1"
	// AgentSecretPurpose is HPKE's info a machine seals an agent's secret under, to its
	// person's clients only (#5308, specs/5308-agent-secrets-sync).
	AgentSecretPurpose = "com.alexecollins.agents.agentsecret.v1"
)

// MachineRecipient and ClientRecipient name what a value is sealed to, as the associated
// data and the sealed records name it.
func MachineRecipient(host string) string { return "m:" + host }

// ClientRecipient is a client's name as a recipient: its id in upper case.
func ClientRecipient(client string) string { return "c:" + strings.ToUpper(client) }

// UserSecretAD is the associated data of a person's secret for one recipient.
func UserSecretAD(user, recipient, name string, version int64) []byte {
	return fmt.Appendf(nil, "usersecret.v1|%s|%s|%s|%d", user, recipient, name, version)
}

// UserSecretADAsk is UserSecretAD with Ask before use bound in (#4014): on adds "|ask", so
// a flag the control plane turned on or off does not open. Off is UserSecretAD as before.
func UserSecretADAsk(user, recipient, name string, version int64, needsApproval bool) []byte {
	ad := UserSecretAD(user, recipient, name, version)
	if needsApproval {
		ad = append(ad, "|ask"...)
	}
	return ad
}

// AgentSecretAD is the associated data of an agent's secret that a machine sealed to one of
// its person's clients (#5308): the person, the machine, the client, the name and the offer,
// and "|ask" when Ask before use is on. A copy moved to another offer, another name or
// another machine's row does not open.
func AgentSecretAD(user, machine, recipient, name, offer string, needsApproval bool) []byte {
	ad := fmt.Appendf(nil, "agentsecret.v1|%s|%s|%s|%s|%s", user, machine, recipient, name, offer)
	if needsApproval {
		ad = append(ad, "|ask"...)
	}
	return ad
}

// Seal is HPKE (P-256, HKDF-SHA256, AES-256-GCM) to a P-256 public key (X9.63), under info
// and with ad: what a client does, and the tests for it.
func Seal(publicKey []byte, info string, ad, value []byte) (wire.SealedEnvelope, error) {
	key, err := ecdh.P256().NewPublicKey(publicKey)
	if err != nil {
		return wire.SealedEnvelope{}, fmt.Errorf("the recipient's key: %w", err)
	}
	recipient, err := hpke.NewDHKEMPublicKey(key)
	if err != nil {
		return wire.SealedEnvelope{}, err
	}
	enc, sender, err := hpke.NewSender(recipient, hpke.HKDFSHA256(), hpke.AES256GCM(), []byte(info))
	if err != nil {
		return wire.SealedEnvelope{}, err
	}
	ciphertext, err := sender.Seal(ad, value)
	if err != nil {
		return wire.SealedEnvelope{}, err
	}
	return wire.SealedEnvelope{Encapsulated: enc, Ciphertext: ciphertext}, nil
}

// Open is Seal's other side, with the recipient's own P-256 private key (raw scalar).
func Open(privateKey []byte, info string, ad []byte, sealed wire.SealedEnvelope) ([]byte, error) {
	private, err := ecdh.P256().NewPrivateKey(privateKey)
	if err != nil {
		return nil, err
	}
	key, err := hpke.NewDHKEMPrivateKey(private)
	if err != nil {
		return nil, err
	}
	recipient, err := hpke.NewRecipient(sealed.Encapsulated, key, hpke.HKDFSHA256(), hpke.AES256GCM(), []byte(info))
	if err != nil {
		return nil, err
	}
	return recipient.Open(ad, sealed.Ciphertext)
}
