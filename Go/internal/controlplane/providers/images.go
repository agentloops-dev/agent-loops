package providers

import (
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Tested machine images (#9619, epic #9616): one step of an image's build, verification or
// clean-up, asked of the provider's workspace_image tool where the provider runs. The control
// plane keeps the catalog (machineimages.go); the provider's account keeps the image bytes.

// ImageArgs is one workspace_image call. Action is build, status, snapshot, inventory,
// delete_image or delete_builder; the rest are what that action needs.
type ImageArgs struct {
	Action      string `json:"action"`
	ID          string `json:"id,omitempty"`
	Name        string `json:"name,omitempty"`
	Region      string `json:"region,omitempty"`
	Base        string `json:"base,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// Imaging is a provider that serves workspace_image.
type Imaging interface {
	Image(args *ImageArgs) (json.RawMessage, error)
}

// Image calls workspace_image on the provider's own server.
func (c *Connection) Image(args *ImageArgs) (json.RawMessage, error) {
	arguments, values := map[string]any{}, map[string]any{}
	for key, value := range map[string]string{"action": args.Action, "id": args.ID, "name": args.Name,
		"region": args.Region, "base": args.Base, "fingerprint": args.Fingerprint} {
		if value != "" {
			arguments[key], values[key] = "{"+key+"}", value
		}
	}
	content, err := c.call(Call{Tool: "workspace_image", Arguments: arguments}, values, c.timing.Quick)
	if err != nil {
		return nil, err
	}
	return json.Marshal(content)
}

// Image asks the machine that carries the provider: it needs providers.carry/7.
func (c *Carried) Image(args *ImageArgs) (json.RawMessage, error) {
	if c.Router.Online(c.machine()) && !c.Router.HostCan(c.machine(), wire.CapProvidersCarry7) {
		return nil, providerFailure("Update the machine that carries this provider to build tested images.")
	}
	options, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	var result json.RawMessage
	err = c.call("image", wire.ProviderCarry{Options: options}, &result)
	return result, err
}

// Image is one image step on a DigitalOcean provider, answered as the tool's JSON.
func (p *Providers) Image(provider string, args *ImageArgs) (json.RawMessage, error) {
	record, ok := p.record(provider)
	if !ok || record.preset() != "digitalocean-api" {
		return nil, providerFailure("Only a DigitalOcean provider builds tested images.")
	}
	out, err := p.providerCall(provider, func(c Provider) (any, error) {
		imaging, ok := c.(Imaging)
		if !ok {
			return nil, providerFailure("This provider cannot build tested images.")
		}
		return imaging.Image(args)
	})
	if err != nil {
		return nil, err
	}
	raw, _ := out.(json.RawMessage)
	return raw, nil
}

// ImagesPreset says a provider is one that builds tested images: DigitalOcean on its API.
func (p *Providers) ImagesPreset(provider string) bool {
	record, ok := p.record(provider)
	return ok && record.preset() == "digitalocean-api"
}

// MayMakeImages says the person may build and use tested images of the provider: one they
// may use, on DigitalOcean's API.
func (p *Providers) MayMakeImages(person, provider string) bool {
	record, ok := p.record(provider)
	return ok && record.preset() == "digitalocean-api" && p.MayUse(person, &record)
}

// ImageVerifierMake makes the machine that verifies a candidate image (#9619): from the
// snapshot, with the image check first in its user data, and no projects. It joins with a new
// host code as a warm pool machine does, and belongs to nobody until it is deleted.
func (p *Providers) ImageVerifierMake(person, provider, name, region, providerImage string) (string, error) {
	options := p.formValues(person, provider)
	options["region"], options["image"], options["verifyImage"] = region, providerImage, "true"
	id := wire.ProviderID(provider)
	created, err := p.create(ProviderCreate{ID: &id, Name: &name, Options: jsonValue(options)}, "tested image",
		&Caller{Person: person})
	if err != nil {
		return "", err
	}
	made, ok := created.(ProviderCreated)
	if !ok {
		return "", fail(CodeProviderFailed, "%s made no machine.", provider)
	}
	return made.Workspace.ID, nil
}

// ListedState is a workspace's state as its provider last listed it, or "".
func (p *Providers) ListedState(provider, workspace string) string {
	return p.listedState(provider, workspace)
}

// imageVerifierWho is the create of a verifier (controlplane's machineimages.go).
const imageVerifierWho = "tested image"

// useTestedImage lays the tested image over a create's options when the request asks for one
// (#9619): tested fails with image_unavailable when there is none, auto makes the machine from
// scratch and says why. Only a verifier's create may ask for the image check.
func (p *Providers) useTestedImage(request *ProviderCreate, person, provider, who string, options *any) (string, string, error) {
	values, _ := (*options).(map[string]any)
	if who != imageVerifierWho && values != nil {
		if _, ok := values["verifyImage"]; ok {
			copied := make(map[string]any, len(values))
			for k, v := range values {
				copied[k] = v
			}
			delete(copied, "verifyImage")
			values, *options = copied, copied
		}
	}
	preference := ""
	if request.ImagePreference != nil {
		preference = *request.ImagePreference
	}
	if preference == "" && request.ImageId != nil {
		preference = "tested"
	}
	if preference == "" || preference == "fresh" {
		return "", "", nil
	}
	region, _ := values["region"].(string)
	image, catalog, reason := "", "", "not_supported"
	if p.hooks.TestedImage != nil && values != nil {
		image, catalog, reason = p.hooks.TestedImage(person, provider, region, deref(request.ImageId))
	}
	if reason != "" {
		if preference == "tested" {
			refused := fail(CodeProviderFailed, "%s", imageWords(reason))
			refused.Data, _ = json.Marshal(map[string]string{"reason": "image_unavailable"})
			return "", "", refused
		}
		return "", reason, nil
	}
	copied := make(map[string]any, len(values))
	for k, v := range values {
		copied[k] = v
	}
	copied["image"] = image
	*options = copied
	return catalog, "", nil
}

func imageWords(reason string) string {
	switch reason {
	case "incompatible":
		return "The tested image no longer matches this region or set-up. Continue with fresh setup?"
	case "not_supported":
		return "This provider has no tested images. Continue with fresh setup?"
	case "no_image":
		return "No tested image for this provider, region, and setup. Continue with fresh setup?"
	}
	return "The tested image is unavailable. Continue with fresh setup?"
}
