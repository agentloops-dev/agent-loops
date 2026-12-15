package workspacecommands

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// AWSSign is how a request to AWS is signed (#1345): Signature Version 4, for one service in
// one region, with the keys in the provider's secrets AWS_ACCESS_KEY_ID and
// AWS_SECRET_ACCESS_KEY, and AWS_SESSION_TOKEN when the keys are a role's.
type AWSSign struct {
	Service string
	Region  string
}

// The secrets a signed request reads.
const (
	AWSKeySecret     = "AWS_ACCESS_KEY_ID"
	AWSSecretSecret  = "AWS_SECRET_ACCESS_KEY"
	AWSSessionSecret = "AWS_SESSION_TOKEN"
)

// signAWS adds SigV4's headers to r, whose body is body, as at now. The query is written
// again in AWS's canonical form, so what is signed is what is sent.
func signAWS(r *http.Request, body []byte, s AWSSign, key, secret, session string, now time.Time) {
	r.URL.RawQuery = strings.ReplaceAll(r.URL.Query().Encode(), "+", "%20")
	hash := sha256.Sum256(body)
	creds := aws.Credentials{AccessKeyID: key, SecretAccessKey: secret, SessionToken: session}
	unsignedHeaders := r.Header.Clone()
	r.Header = make(http.Header)
	length := r.ContentLength
	r.ContentLength = 0
	defer func() {
		r.ContentLength = length
		for name, values := range unsignedHeaders {
			r.Header[name] = values
		}
	}()
	if err := v4.NewSigner().SignHTTP(r.Context(), creds, r, hex.EncodeToString(hash[:]), s.Service, s.Region, now); err != nil {
		panic(err)
	}
}

// xmlValue reads an XML answer, as AWS's Query APIs give, into the values a JSON answer
// has, so the same paths read it: the root element's content. An element with children is
// an object of them; a list (its children all <item>, or its name ending in Set, as EC2
// names them) is an array; anything else is its text.
func xmlValue(data []byte) (any, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		if start, ok := token.(xml.StartElement); ok {
			return element(d, start.Name.Local)
		}
	}
}

// xmlChild is one child element of an XML element: its name and its value.
type xmlChild struct {
	name  string
	value any
}

func element(d *xml.Decoder, name string) (any, error) {
	var children []xmlChild
	var text strings.Builder
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.StartElement:
			v, err := element(d, t.Name.Local)
			if err != nil {
				return nil, err
			}
			children = append(children, xmlChild{t.Name.Local, v})
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			return elementValue(name, children, text.String()), nil
		}
	}
	return nil, io.ErrUnexpectedEOF
}

// elementValue is the value of a closed element: an array when it is a list, its text
// when it has no children, else an object of its children (the first of each name).
func elementValue(name string, children []xmlChild, text string) any {
	if isXMLList(name, children) {
		out := make([]any, len(children))
		for i, c := range children {
			out[i] = c.value
		}
		return out
	}
	if len(children) == 0 {
		return strings.TrimSpace(text)
	}
	out := map[string]any{}
	for _, c := range children {
		if _, taken := out[c.name]; !taken {
			out[c.name] = c.value
		}
	}
	return out
}

// isXMLList says if an element is a list: its name ends in Set, or its children are all
// <item>.
func isXMLList(name string, children []xmlChild) bool {
	if strings.HasSuffix(name, "Set") && name != "Set" {
		return true
	}
	if len(children) == 0 {
		return false
	}
	for _, c := range children {
		if c.name != "item" {
			return false
		}
	}
	return true
}
