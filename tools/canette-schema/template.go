package main

import "github.com/invopop/jsonschema"

// The canette-template.yaml format. Templates are parsed by the API
// (apps/api/src/services/templates.ts), not by a Go service, so these types
// exist only to generate the schema. apps/api/tests/schema/schema.test.ts
// checks that these fields match the ones the API reads, in both directions.

// TemplateFile is a canette-template.yaml file.
type TemplateFile struct {
	// Template display name, shown in the template wizard.
	Name string `yaml:"name" jsonschema:"required"`
	// Optional subtitle shown under the name in the wizard.
	Description string `yaml:"description,omitempty"`
	// The apps to create, at least one. Each app is reviewed in the wizard
	// before anything is created.
	Apps []TemplateApp `yaml:"apps" jsonschema:"required,minItems=1"`
}

// TemplateApp is one app in a template. Besides the fields below, it accepts
// every canette.yaml field (runtime, resources, replicas, healthcheck,
// ingress, security, build); those are stored as the app's canette config.
type TemplateApp struct {
	// App display name.
	Name string `yaml:"name" jsonschema:"required"`
	// Suggested app slug, unique within the template: lowercase letters,
	// digits and hyphens, 1-63 characters, starting and ending with a letter
	// or digit. Other apps can reference it as {{apps.<slug>.slug}} in env
	// values and in a secret's value_from.
	Slug string `yaml:"slug" jsonschema:"required,pattern=^[a-z0-9]([a-z0-9-]{0\\,61}[a-z0-9])?$"`
	// Where the app's image comes from: "git" builds the image from a Git
	// repository, "image" deploys an existing container image.
	SourceType string `yaml:"source_type,omitempty" jsonschema:"enum=git,enum=image,default=git"`
	// "web" gets a public URL, "private" is reachable only inside the
	// cluster, "cronjob" runs on a schedule and needs schedule.
	DeploymentType string `yaml:"deployment_type,omitempty" jsonschema:"enum=web,enum=private,enum=cronjob,default=web"`
	// Git repository URL, for source_type git.
	GitURL string `yaml:"git_url,omitempty" jsonschema:"example=https://github.com/org/repo"`
	// Branch to build, for source_type git. Defaults to "main".
	GitBranch string `yaml:"git_branch,omitempty" jsonschema:"default=main"`
	// ID of a canette Git credential for a private repository.
	GitCredentialID string `yaml:"git_credential_id,omitempty"`
	// Subdirectory of the repository that contains the app. Defaults to the
	// repository root.
	AppPath string `yaml:"app_path,omitempty"`
	// Container image to deploy, for source_type image, e.g. "nginx" or
	// "ghcr.io/org/app".
	ImageURL string `yaml:"image_url,omitempty" jsonschema:"example=nginx"`
	// Image tag, for source_type image. Defaults to "latest".
	ImageTag string `yaml:"image_tag,omitempty" jsonschema:"example=latest"`
	// Port the app listens on; canette sets PORT to this value. Not used for
	// deployment_type cronjob.
	Port int `yaml:"port,omitempty" jsonschema:"minimum=1,maximum=65535,example=3000"`
	// When a cronjob app runs, required for deployment_type cronjob: a
	// standard 5-field cron expression or @hourly, @daily, @weekly,
	// @monthly, @yearly or @midnight.
	Schedule string `yaml:"schedule,omitempty" jsonschema:"example=0 2 * * *"`
	// Plaintext environment variables, shown and editable in the wizard.
	// Values may reference other apps as {{apps.<slug>.slug}}. PORT is
	// reserved.
	Env map[string]string `yaml:"env,omitempty"`
	// Secrets the app needs. The wizard asks for their values, which are
	// never stored in the template, or builds them from other secrets with
	// value_from.
	Secrets []TemplateSecret `yaml:"secrets,omitempty"`
	// Volumes to mount, created together with the app, before its first
	// deploy. Mount paths must be unique within the app. An app with a pvc
	// volume can't have replicas above 1.
	Volumes []TemplateVolume `yaml:"volumes,omitempty"`
}

// TemplateVolume is a volume created with the app. canette names it after its
// mount path.
type TemplateVolume struct {
	// "pvc" is a persistent disk that survives restarts and redeploys, for
	// databases and uploads. "emptyDir" is scratch space, cleared on every
	// restart. "configmap" mounts a single file with the given content.
	Type string `yaml:"type" jsonschema:"required,enum=pvc,enum=emptyDir,enum=configmap"`
	// Absolute path in the container: a directory for pvc and emptyDir, the
	// file itself for configmap. pvc and emptyDir can't be mounted over
	// system directories such as /var or /etc: use a path like /data.
	MountPath string `yaml:"mount_path" jsonschema:"required,pattern=^/,maxLength=253,example=/data"`
	// Settings that depend on the type.
	Config TemplateVolumeConfig `yaml:"config,omitempty"`
}

// TemplateVolumeConfig holds the size or the content of a volume.
type TemplateVolumeConfig struct {
	// Size as a Kubernetes quantity. Required for pvc, where it can't be
	// changed later; an optional limit for emptyDir.
	Size string `yaml:"size,omitempty" jsonschema:"example=5Gi"`
	// File content, required for configmap. Stored in plaintext, so never put
	// secrets in it.
	Content string `yaml:"content,omitempty"`
}

// TemplateSecret is a secret name, or an object with a name and either a
// description that guides whoever fills in the value, or a value_from.
type TemplateSecret struct {
	Name        string
	Description string
	ValueFrom   string
}

// JSONSchema describes the two accepted forms of a template secret.
func (TemplateSecret) JSONSchema() *jsonschema.Schema {
	props := jsonschema.NewProperties()
	props.Set("name", &jsonschema.Schema{Type: "string", Description: "Secret name, e.g. DATABASE_URL."})
	props.Set("description", &jsonschema.Schema{Type: "string", Description: "Shown in the wizard next to the value field."})
	props.Set("value_from", &jsonschema.Schema{
		Type: "string",
		Description: "Builds the value from secrets of apps in this template, so a password is entered once. " +
			"{{apps.<slug>.secrets.<KEY>}} is a secret listed on that app, {{apps.<slug>.slug}} its slug, which is also its hostname. " +
			"Add | urlencode to a secret used inside a URL. At least one secret reference is required, " +
			"and the referenced secret can't use value_from itself.",
		Examples: []any{"postgres://app:{{apps.db.secrets.POSTGRES_PASSWORD | urlencode}}@{{apps.db.slug}}:5432/app"},
	})
	return &jsonschema.Schema{
		Description: "A secret name, or an object with a name and optionally a description, or a value_from that builds the value from other secrets.",
		OneOf: []*jsonschema.Schema{
			{Type: "string", Description: "Secret name, e.g. DATABASE_URL."},
			{Type: "object", Properties: props, Required: []string{"name"}},
		},
	}
}
