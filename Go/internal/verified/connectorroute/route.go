// Package connectorroute checks the scope of project event routes and recipients.
package connectorroute

// Source identifies an active connection and a source verified on that connection.
type Source struct {
	Organisation string
	Connection   string
	ID           string
	Active       bool
}

// Route links a verified source to a project.
type Route struct {
	Organisation        string
	Connection          string
	Source              string
	ProjectOrganisation string
	Project             string
	Active              bool
}

// Recipient holds the access state of a machine key for a project.
type Recipient struct {
	Organisation string
	Project      string
	Machine      string
	Key          string
	Approved     bool
	Revoked      bool
}

// RouteAllowed reports whether an active source can deliver on this project route.
//
//lean:ensures result == (source.Active && source.Organisation != "" && source.Connection != "" && source.ID != "" && route.Active && route.Organisation == source.Organisation && route.ProjectOrganisation == source.Organisation && route.Connection == source.Connection && route.Source == source.ID && route.Project != "")
func RouteAllowed(source Source, route Route) bool { //nolint:gocritic // keep the value signature used by the route proof
	return source.Active && source.Organisation != "" && source.Connection != "" && source.ID != "" &&
		route.Active && route.Organisation == source.Organisation && route.ProjectOrganisation == source.Organisation &&
		route.Connection == source.Connection && route.Source == source.ID && route.Project != ""
}

// RecipientAllowed reports whether this key can receive a payload for the project.
//
//lean:ensures result == (hasPayload && organisation != "" && project != "" && recipient.Organisation == organisation && recipient.Project == project && recipient.Machine != "" && recipient.Key != "" && recipient.Approved && !recipient.Revoked)
func RecipientAllowed(hasPayload bool, organisation, project string, recipient Recipient) bool {
	return hasPayload && organisation != "" && project != "" &&
		recipient.Organisation == organisation && recipient.Project == project &&
		recipient.Machine != "" && recipient.Key != "" && recipient.Approved && !recipient.Revoked
}
