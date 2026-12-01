package accesslog

import "os"

// Common values for Source.Deployment. Any string is accepted.
const (
	DeploymentSaaS      = "saas"
	DeploymentOnPremise = "onpremise"
)

// Source identifies the installation that produced an event. It is fixed per
// process; the tenant of a single request is recorded on Actor.
type Source struct {
	// Environment is, for example, "production" or "staging".
	Environment string `json:"environment,omitempty" bson:"environment,omitempty"`
	// Deployment is, for example, DeploymentSaaS or DeploymentOnPremise.
	Deployment string `json:"deployment,omitempty" bson:"deployment,omitempty"`
	// InstanceID identifies one installation, such as a customer site.
	InstanceID string `json:"instance_id,omitempty" bson:"instance_id,omitempty"`
	Region     string `json:"region,omitempty" bson:"region,omitempty"`
	// Version is the version of the producing application.
	Version string `json:"version,omitempty" bson:"version,omitempty"`
	// Host defaults to the machine host name when Source is configured.
	Host       string            `json:"host,omitempty" bson:"host,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty" bson:"attributes,omitempty"`
}

func (s Source) isZero() bool {
	return s.Environment == "" && s.Deployment == "" && s.InstanceID == "" &&
		s.Region == "" && s.Version == "" && s.Host == "" && len(s.Attributes) == 0
}

// resolveSource returns a private copy of the configured source, or nil.
func resolveSource(s Source) *Source {
	if s.isZero() {
		return nil
	}
	if len(s.Attributes) > 0 {
		attributes := make(map[string]string, len(s.Attributes))
		for key, value := range s.Attributes {
			attributes[key] = value
		}
		s.Attributes = attributes
	}
	if s.Host == "" {
		if host, err := os.Hostname(); err == nil {
			s.Host = host
		}
	}
	return &s
}
