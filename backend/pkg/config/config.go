package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/klog/v2"
	"sigs.k8s.io/yaml"
)

const (
	UIDSourceDefault                           = "default"
	UIDSourceNone                              = "none"
	UIDSourceLDAP                              = "ldap"
	UIDSourceRID                               = "rid"
	UIDSourceExternal                          = "external"
	DefaultTensorboardIdleTimeoutSeconds int64 = 16 * 60 * 60
)

// ImagePullSecret identifies a Kubernetes pull secret in the workload namespace.
type ImagePullSecret struct {
	Name string `json:"name"`
}

// TensorboardConfig configures the image used by dynamically created TensorBoard workloads.
type TensorboardConfig struct {
	Image              string              `json:"image"`
	ImagePullPolicy    string              `json:"imagePullPolicy"`
	ImagePullSecrets   []ImagePullSecret   `json:"imagePullSecrets,omitempty"`
	IngressAuthEnabled *bool               `json:"ingressAuthEnabled,omitempty"`
	IdleTimeoutSeconds *int64              `json:"idleTimeoutSeconds,omitempty"`
	NodeSelector       map[string]string   `json:"nodeSelector,omitempty"`
	Tolerations        []corev1.Toleration `json:"tolerations,omitempty"`
	Affinity           *corev1.Affinity    `json:"affinity,omitempty"`
}

// IsIngressAuthEnabled keeps Ingress authentication enabled unless an
// administrator explicitly disables it for a local development environment.
func (c *TensorboardConfig) IsIngressAuthEnabled() bool {
	return c.IngressAuthEnabled == nil || *c.IngressAuthEnabled
}

// GetIdleTimeoutSeconds preserves the default for existing backend configurations.
func (c *TensorboardConfig) GetIdleTimeoutSeconds() int64 {
	if c.IdleTimeoutSeconds == nil {
		return DefaultTensorboardIdleTimeoutSeconds
	}
	return *c.IdleTimeoutSeconds
}

func (c *TensorboardConfig) validationErrors() []string {
	var errors []string
	if c.IdleTimeoutSeconds != nil && *c.IdleTimeoutSeconds <= 0 {
		errors = append(errors, "tensorboard.idleTimeoutSeconds must be greater than 0")
	}
	if c.Image == "" && c.ImagePullPolicy == "" && len(c.ImagePullSecrets) == 0 {
		return errors
	}

	if strings.TrimSpace(c.Image) == "" {
		errors = append(errors, "tensorboard.image is required")
	}
	switch c.ImagePullPolicy {
	case "Always", "IfNotPresent", "Never":
		// Valid Kubernetes image pull policies.
	default:
		errors = append(errors, "tensorboard.imagePullPolicy must be one of Always, IfNotPresent, or Never")
	}
	for i, secret := range c.ImagePullSecrets {
		if strings.TrimSpace(secret.Name) == "" {
			errors = append(errors, fmt.Sprintf("tensorboard.imagePullSecrets[%d].name is required", i))
		}
	}
	return errors
}

func (c *TensorboardConfig) logSummary() {
	if c.Image == "" {
		return
	}
	klog.Infof("TensorBoard Image: %s (pull policy: %s, pull secrets: %d)",
		c.Image, c.ImagePullPolicy, len(c.ImagePullSecrets))
}

type Config struct {
	// UserFields controls user management presentation independently of authentication.
	UserFields map[string]UserFieldConfig `json:"userFields"`

	// EnableLeaderElection enables leader election for controller manager to ensure high availability.
	// Optional: Defaults to false if not specified.
	EnableLeaderElection bool `json:"enableLeaderElection"`

	// DisableBackgroundWorkers serves the API alongside an existing deployment without another controller or cron scheduler.
	DisableBackgroundWorkers bool `json:"disableBackgroundWorkers,omitempty"`

	// Host defines the domain name or IP address that the server will bind to.
	// Required: Must be specified for the server to start.
	Host string `json:"host"`

	// Port defines the network port that the server endpoint will listen on.
	// Required: Must be specified for the server to start.
	Port string `json:"port"`

	// SchedulerExtenderPort defines the port serving volcano's extender plugin callbacks.
	// Optional: an empty value leaves the endpoint unregistered, so volcano is never answered.
	SchedulerExtenderPort string `json:"schedulerExtenderPort"`

	// Namespaces contains Kubernetes namespace configurations for different resources.
	// Required: Both Job and Image namespaces must be specified.
	Namespaces struct {
		// Job namespace where job resources will be created and managed.
		// Required: Must be a valid Kubernetes namespace.
		Job string `json:"job"`

		// Image namespace where image resources will be stored and managed.
		// Required: Must be a valid Kubernetes namespace.
		Image string `json:"image"`
	} `json:"namespaces"`

	// PrometheusAPI specifies the endpoint URL for Prometheus API used for metrics and monitoring.
	// Optional: If not specified, Prometheus integration will be disabled.
	PrometheusAPI string `json:"prometheusAPI"`

	// Postgres contains PostgreSQL database connection configuration.
	// Required: All fields must be specified for database connectivity.
	Postgres struct {
		// Host is the PostgreSQL server hostname or IP address.
		// Required: Must be reachable from the application.
		Host string `json:"host"`

		// Port is the PostgreSQL server port number.
		// Required: Typically 5432 for PostgreSQL.
		Port string `json:"port"`

		// DBName is the name of the database to connect to.
		// Required: Database must exist and be accessible.
		DBName string `json:"dbname"`

		// User is the database username for authentication.
		// Required: User must have appropriate permissions.
		User string `json:"user"`

		// Password is the database password for authentication.
		// Required: Must match the specified user's password.
		Password string `json:"password"`

		// SSLMode specifies the SSL/TLS mode for database connection.
		// Optional: Defaults to "disable" if not specified.
		SSLMode string `json:"sslmode"`

		// TimeZone specifies the time zone for database connections.
		// Optional: Defaults to system time zone if not specified.
		TimeZone string `json:"TimeZone"`
	} `json:"postgres"`

	// Storage contains persistent volume claim and path prefix configurations.
	// Required: All PVC names and prefix paths must be specified.
	Storage struct {
		LargeFileUpload struct {
			// Limits cover active upload sessions across storage replicas.
			MaxActivePerUser int `json:"maxActivePerUser,omitempty"`
			MaxActiveTotal   int `json:"maxActiveTotal,omitempty"`
			// MaxMiBPerSecond caps each stream. Zero uses the default.
			MaxMiBPerSecond int `json:"maxMiBPerSecond,omitempty"`
			// Shared staging budgets apply even on storage without directory quotas.
			MaxStagingGiBPerUser       int `json:"maxStagingGiBPerUser,omitempty"`
			MaxStagingGiBTotal         int `json:"maxStagingGiBTotal,omitempty"`
			VerificationTimeoutMinutes int `json:"verificationTimeoutMinutes,omitempty"`
		} `json:"largeFileUpload,omitempty"`

		Reclaim struct {
			Enabled          bool   `json:"enabled,omitempty"`
			StorageKey       string `json:"storageKey,omitempty"`
			StorageServerURL string `json:"storageServerURL,omitempty"`
		} `json:"reclaim,omitempty"`
		// BlockedPublicPaths adds exact logical roots excluded from user resource selection.
		BlockedPublicPaths []string `json:"blockedPublicPaths,omitempty"`
		// Quota configures how CephFS directory quotas are read and written.
		Quota struct {
			// Enabled explicitly enables CephFS usage and quota management.
			// Nil and false both keep the feature disabled.
			Enabled *bool `json:"enabled,omitempty"`

			// Provider selects auto, storageServer, toolbox, or disabled.
			// Auto prefers storage-server and falls back to a Rook Ceph toolbox.
			Provider string `json:"provider,omitempty"`

			// StorageServerURL is the internal storage-server endpoint.
			// If empty, the service URL is derived from Namespaces.Job.
			StorageServerURL string `json:"storageServerURL,omitempty"`

			// RookNamespace contains the optional Rook Ceph toolbox and CephClient resources.
			RookNamespace string `json:"rookNamespace,omitempty"`

			// CephFSCSIDriver identifies the CephFS CSI driver used by the shared storage PV.
			// If empty, it is derived from RookNamespace.
			CephFSCSIDriver string `json:"cephFSCSIDriver,omitempty"`

			// ToolboxLabelSelector selects the optional Rook toolbox Pod.
			ToolboxLabelSelector string `json:"toolboxLabelSelector,omitempty"`

			// CephFSName is used only when the shared PV does not expose fsName.
			CephFSName string `json:"cephFSName,omitempty"`
		} `json:"quota,omitempty"`

		PVC struct {
			// ReadWriteMany is the name of the ReadWriteMany Persistent Volume Claim for shared storage.
			// Required: PVC must exist in the cluster with ReadWriteMany access mode.
			ReadWriteMany string `json:"readWriteMany"`

			// ReadOnlyMany is the name of the ReadOnlyMany Persistent Volume Claim for datasets and models.
			// It should be a link to the same underlying storage as ReadWriteMany.
			// Optional: If not specified, datasets and models will be mounted as read-write.
			ReadOnlyMany *string `json:"readOnlyMany,omitempty"`
		} `json:"pvc"`

		// Prefix contains path prefixes for different types of storage locations.
		// Required: All prefix paths must be specified.
		Prefix struct {
			// User prefix for user-specific storage paths.
			// Required: Must be a valid path within the storage system.
			User string `json:"user"`

			// Account prefix for account-related storage paths.
			// Required: Must be a valid path within the storage system.
			Account string `json:"account"`

			// Public prefix for publicly accessible storage paths.
			// Required: Must be a valid path within the storage system.
			Public string `json:"public"`
		} `json:"prefix"`
	} `json:"storage"`

	// Secrets contains Kubernetes secret names for various security components.
	// Required: All secret names must correspond to existing Kubernetes secrets.
	Secrets struct {
		// TLSSecretName is the name of the Kubernetes secret containing TLS certificates for HTTPS.
		// Required: Secret must contain 'tls.crt' and 'tls.key' keys.
		TLSSecretName string `json:"tlsSecretName"`

		// TLSForwardSecretName is the name of the Kubernetes secret for TLS forwarding configuration.
		// Required: Secret must contain appropriate forwarding certificates.
		TLSForwardSecretName string `json:"tlsForwardSecretName"`

		// ImagePullSecretName is the name of the Kubernetes secret for pulling container images from private registries.
		// Optional: If not specified, no image pull secret will be used.
		ImagePullSecretName string `json:"imagePullSecretName"`
	}

	// ModelDownload contains configurations for model download functionality.
	// Optional: If not specified, default values will be used.
	ModelDownload struct {
		// Image is the container image used for model download jobs.
		// Optional: Defaults to the public Crater downloader image if not specified.
		Image string `json:"image"`
		// HuggingFaceEndpoint is the Hub base URL used by download jobs.
		// Optional: Defaults to the official Hugging Face Hub.
		HuggingFaceEndpoint string `json:"huggingFaceEndpoint"`
		// ModelScopeEndpoint is the ModelScope base URL used by download jobs.
		// Optional: Defaults to the official ModelScope service.
		ModelScopeEndpoint string `json:"modelScopeEndpoint"`
	} `json:"modelDownload"`

	// Tensorboard configures dynamically created TensorBoard workloads.
	// The backend requires Image and ImagePullPolicy when creating a panel.
	Tensorboard TensorboardConfig `json:"tensorboard"`

	// ModelMetadata configures background metadata refresh endpoints and cache limits.
	// Endpoints are tried in order and must be selected by each deployment administrator.
	ModelMetadata struct {
		HuggingFaceEndpoints []string `json:"huggingFaceEndpoints"`
		ModelScopeEndpoints  []string `json:"modelScopeEndpoints"`
		LogoAllowedHosts     []string `json:"logoAllowedHosts"`
		LogicalPublicPrefix  string   `json:"logicalPublicPrefix"`
		TimeoutSeconds       int      `json:"timeoutSeconds"`
		MaxLogoBytes         int64    `json:"maxLogoBytes"`
	} `json:"modelMetadata"`

	// Registry contains container registry configuration for image storage and building.
	// Optional: Disabling Harbor does not disable platform checks.
	Registry struct {
		// Enable toggles container registry integration.
		// Optional: Defaults to false if not specified.
		Enable bool `json:"enable"`

		// InternalRegistries permits private addresses for anonymous HTTPS platform checks.
		// Entries are exact registry authorities, independent of Harbor integration.
		InternalRegistries []string `json:"internalRegistries,omitempty"`

		// Harbor contains configuration for Harbor container registry integration.
		// Required if Registry.Enable is true: All Harbor fields must be specified.
		Harbor struct {
			// Server is the Harbor registry server URL.
			// Required: Must be a valid Harbor instance URL.
			Server string `json:"server"`

			// User is the username for Harbor authentication.
			// Required: User must have appropriate permissions in Harbor.
			User string `json:"user"`

			// Password is the password for Harbor authentication.
			// Required: Must match the specified user's password.
			Password string `json:"password"`
		} `json:"harbor"`

		// BuildTools contains configuration for container image building tools and proxies.
		// Required if Registry.Enable is true.
		BuildTools struct {
			// ProxyConfig contains HTTP proxy settings for build environments and Hugging Face download Jobs.
			// Optional: If not specified, builds and downloads will not use an explicit proxy.
			ProxyConfig struct {
				// HTTPSProxy is the HTTPS proxy URL for build environments and Hugging Face downloads.
				// Optional: If not specified, HTTPS traffic will not be proxied.
				HTTPSProxy string `json:"httpsProxy"`

				// HTTPProxy is the HTTP proxy URL for build environments and Hugging Face downloads.
				// Optional: If not specified, HTTP traffic will not be proxied.
				HTTPProxy string `json:"httpProxy"`

				// NoProxy is a comma-separated list of domains that should not be proxied.
				// Optional: If not specified, all traffic will go through the proxy.
				NoProxy string `json:"noProxy"`
			} `json:"proxyConfig"`

			// Images contains container image references for various build tools.
			// Required if Registry.Enable is true.
			Images struct {
				// Buildx image for Docker Buildx multi-platform builds.
				// Required if Registry.Enable is true.
				Buildx string `json:"buildx"`

				// Nerdctl image for containerd-based builds.
				// Required if Registry.Enable is true.
				Nerdctl string `json:"nerdctl"`

				// Envd image for environment-based development builds.
				// Required if Registry.Enable is true.
				Envd string `json:"envd"`
			} `json:"images"`
		} `json:"buildTools"`
	} `json:"registry"`

	// SMTP contains configuration for email notifications via SMTP.
	// Optional: If Enable is false, email notifications will be disabled.
	SMTP struct {
		// Enable toggles SMTP email functionality.
		// Optional: Defaults to false if not specified.
		Enable bool `json:"enable"`

		// Host is the SMTP server hostname or IP address.
		// Required if Enable is true: Must be a valid SMTP server.
		Host string `json:"host"`

		// Port is the SMTP server port number.
		// Required if Enable is true: Typically 25, 465, or 587.
		Port string `json:"port"`

		// InsecureSkipVerify disables SMTP TLS certificate and hostname verification.
		// Optional: Defaults to false. Enable only for servers with untrusted self-signed certificates.
		InsecureSkipVerify bool `json:"insecureSkipVerify"`

		// User is the username for SMTP authentication.
		// Required if Enable is true: Must be a valid SMTP user.
		User string `json:"user"`

		// Password is the password for SMTP authentication.
		// Required if Enable is true: Must match the specified user's password.
		Password string `json:"password"`

		// Notify is the default email address for system notifications.
		// Required if Enable is true: Must be a valid email address.
		Notify string `json:"notify"`
	} `json:"smtp"`

	// Auth contains configuration for various authentication methods and tokens.
	Auth struct {
		// AccountMatching is empty for username-only lookup across all providers.
		AccountMatching string `json:"accountMatching"`

		// Token contains authentication token configuration for JWT-based authentication.
		Token struct {
			// AccessTokenSecret is the secret key used to sign JWT access tokens.
			AccessTokenSecret string `json:"accessTokenSecret"`
			// RefreshTokenSecret is the secret key used to sign JWT refresh tokens.
			RefreshTokenSecret string `json:"refreshTokenSecret"`
		} `json:"token"`

		SSO SSOConfig `json:"sso"`

		// LDAP authentication settings.
		LDAP struct {
			// Enable toggles LDAP authentication.
			// Optional: Defaults to false if not specified.
			Enable bool `json:"enable"`

			// Alias is a short display name for this auth method (e.g., "ACT", "SJTU").
			// The UI will append suffixes like "登录" or "统一身份认证", so keep it brief.
			// Optional: If empty, frontend falls back to "LDAP".
			Alias string `json:"alias"`

			// Help is the description shown in a tooltip for this auth method.
			// Optional: If empty, frontend shows a default description.
			Help string `json:"help"`

			// Server connection settings.
			Server struct {
				// Address is the LDAP server address (host:port).
				Address string `json:"address"`
				// BaseDN is the search base.
				BaseDN string `json:"baseDN"`
				// BindDN is the account for initial bind.
				BindDN string `json:"bindDN"`
				// BindPassword is the password for initial bind.
				BindPassword string `json:"bindPassword"`
			} `json:"server"`

			// AttributeMapping defines how LDAP attributes map to User fields.
			AttributeMapping struct {
				// Username is the LDAP attribute for login name.
				Username string `json:"username"`
				// DisplayName maps to user's nickname.
				DisplayName string `json:"displayName"`
				// Email maps to user's email.
				Email          string `json:"email"`
				EmployeeNumber string `json:"employeeNumber"`
				// Identity maps to an optional profile identity or position, not an authorization role.
				Identity string `json:"identity"`
				// Teacher maps to user's teacher/advisor.
				Teacher string `json:"teacher"`
				// Group maps to user's group.
				Group string `json:"group"`
				// Phone maps to user's phone.
				Phone string `json:"phone"`
				// ExpiredAt maps to user's account expiration.
				ExpiredAt string `json:"expiredAt"`
			} `json:"attributeMapping"`

			// UID contains settings for UID/GID acquisition.
			UID struct {
				// Source defines where to get UID/GID ("default", "ldap", "rid", "external").
				// "default" (Recommended for standard LDAP): Uses default UID=1001, GID=1001.
				// "rid" (Recommended for AD): Calculates UID/GID from LDAP objectSid using RID + offset.
				// "ldap": Fetches UID/GID from specified LDAP attributes.
				// "external" (Deprecated): Fetches UID/GID from an external HTTP service.
				Source string `json:"source"`
				// RID contains settings for "rid" source calculation.
				RID struct {
					// Offset is the starting UID/GID offset (e.g., 10000).
					Offset int `json:"offset"`
					// SIDAttribute is the LDAP attribute storing the binary SID (defaults to "objectSid").
					SIDAttribute string `json:"sidAttribute"`
					// PGIDAttribute is the LDAP attribute storing the primary group RID (defaults to "primaryGroupID").
					PGIDAttribute string `json:"pgidAttribute"`
				} `json:"rid"`
				// LDAPAttribute defines attribute names when source is "ldap".
				LDAPAttribute struct {
					UID string `json:"uid"`
					GID string `json:"gid"`
				} `json:"ldapAttribute"`
				// ExternalService defines service details when source is "external".
				// @Deprecated: Use "rid" source instead for direct calculation.
				ExternalService struct {
					URL     string `json:"url"`
					Timeout int    `json:"timeout"`
				} `json:"externalService"`
			} `json:"uid"`
		} `json:"ldap"`

		// Normal contains settings for local database-based authentication.
		Normal struct {
			// AllowRegister allows users to sign up via the platform.
			AllowRegister bool `json:"allowRegister"`
			// AllowLogin allows users to login using local credentials when LDAP is enabled.
			AllowLogin bool `json:"allowLogin"`
		} `json:"normal"`
	} `json:"auth"`

	// SchedulerPlugins contains configuration for Kubernetes scheduler plugin integrations.
	// Optional: Individual plugins can be enabled/disabled independently.
	SchedulerPlugins struct {
		// EMIAS contains configuration for AI Job scheduler plugin.
		// Optional: If Enable is false, EMIAS plugin will be disabled.
		EMIAS struct {
			// Enable toggles the EMIAS scheduler plugin.
			// Optional: Defaults to false if not specified.
			Enable bool `json:"enable"`

			// EnableProfiling toggles profiling capabilities for the EMIAS plugin.
			// Optional: Defaults to false if not specified.
			EnableProfiling bool `json:"enableProfiling"`

			// ProfilingTimeout specifies the timeout in seconds for profiling operations.
			// Optional: Defaults to 30 seconds if not specified.
			ProfilingTimeout int `json:"profilingTimeout"`
		} `json:"aijob"`

		// SEACS contains configuration for SP Job scheduler plugin with prediction capabilities.
		// Optional: If Enable is false, SEACS plugin will be disabled.
		SEACS struct {
			// Enable toggles the SEACS scheduler plugin.
			// Optional: Defaults to false if not specified.
			Enable bool `json:"enable"`

			// PredictionServiceAddress is the endpoint URL for the prediction service used by SEACS.
			// Required if Enable is true: Must be a valid prediction service endpoint.
			PredictionServiceAddress string `json:"predictionServiceAddress"`
		} `json:"spjob"`
	} `json:"schedulerPlugins"`
}

// ValidateConfig validates the configuration structure and checks for required fields
//
//nolint:gocyclo // This is long but simple.
func (c *Config) ValidateConfig() error {
	errors := slices.Concat(c.validateUserFields(), c.validateSSO(), c.validateAccountMatching())

	// Validate basic required fields
	if c.Host == "" {
		errors = append(errors, "host is required")
	}
	if c.Port == "" {
		errors = append(errors, "port is required")
	}

	// Validate namespaces
	if c.Namespaces.Job == "" {
		errors = append(errors, "namespaces.job is required")
	}
	if c.Namespaces.Image == "" {
		errors = append(errors, "namespaces.image is required")
	}

	// Validate auth configuration
	for name, secret := range map[string]string{
		"accessTokenSecret":  c.Auth.Token.AccessTokenSecret,
		"refreshTokenSecret": c.Auth.Token.RefreshTokenSecret,
	} {
		switch strings.TrimSpace(secret) {
		case "", "example-access-token", "example-refresh-token", "<MUSTEDIT>":
			errors = append(errors, "auth.token."+name+" must be set to a private, randomly generated secret (public example values are forbidden)")
		}
	}

	// Validate postgres configuration
	if c.Postgres.Host == "" {
		errors = append(errors, "postgres.host is required")
	}
	if c.Postgres.Port == "" {
		errors = append(errors, "postgres.port is required")
	}
	if c.Postgres.DBName == "" {
		errors = append(errors, "postgres.dbname is required")
	}
	if c.Postgres.User == "" {
		errors = append(errors, "postgres.user is required")
	}
	if c.Postgres.Password == "" {
		errors = append(errors, "postgres.password is required")
	}

	// Validate TensorBoard configuration when present. Storage-only binaries use
	// the same Config type and do not need this workload-specific section.
	errors = append(errors, c.Tensorboard.validationErrors()...)

	// Validate storage configuration
	if c.Storage.PVC.ReadWriteMany == "" {
		errors = append(errors, "storage.pvc.rwxpvcName is required")
	}
	if c.Storage.Prefix.User == "" {
		errors = append(errors, "storage.prefix.user is required")
	}
	if c.Storage.Prefix.Account == "" {
		errors = append(errors, "storage.prefix.account is required")
	}
	if c.Storage.Prefix.Public == "" {
		errors = append(errors, "storage.prefix.public is required")
	}
	if !isStorageQuotaProviderValid(c.Storage.Quota.Provider) {
		errors = append(errors, fmt.Sprintf("invalid storage.quota.provider: %s", c.Storage.Quota.Provider))
	}

	// Validate secrets configuration
	if c.Secrets.TLSSecretName == "" {
		errors = append(errors, "secrets.tlsSecretName is required")
	}
	if c.Secrets.TLSForwardSecretName == "" {
		errors = append(errors, "secrets.tlsForwardSecretName is required")
	}

	errors = append(errors, c.validateRegistry()...)

	if c.SMTP.Enable {
		if c.SMTP.Host == "" {
			errors = append(errors, "smtp.host is required when smtp is enabled")
		}
		if c.SMTP.Port == "" {
			errors = append(errors, "smtp.port is required when smtp is enabled")
		}
		if c.SMTP.User == "" {
			errors = append(errors, "smtp.user is required when smtp is enabled")
		}
		if c.SMTP.Password == "" {
			errors = append(errors, "smtp.password is required when smtp is enabled")
		}
		if c.SMTP.Notify == "" {
			errors = append(errors, "smtp.notify is required when smtp is enabled")
		}
	}

	if c.Auth.LDAP.Enable {
		if c.Auth.LDAP.Server.BindDN == "" {
			errors = append(errors, "auth.ldap.server.bindDN is required when ldap is enabled")
		}
		if c.Auth.LDAP.Server.BindPassword == "" {
			errors = append(errors, "auth.ldap.server.bindPassword is required when ldap is enabled")
		}
		if c.Auth.LDAP.Server.Address == "" {
			errors = append(errors, "auth.ldap.server.address is required when ldap is enabled")
		}
		if c.Auth.LDAP.Server.BaseDN == "" {
			errors = append(errors, "auth.ldap.server.baseDN is required when ldap is enabled")
		}
		if c.Auth.LDAP.AttributeMapping.Username == "" {
			errors = append(errors, "auth.ldap.attributeMapping.username is required when ldap is enabled")
		}
		if c.Auth.LDAP.AttributeMapping.DisplayName == "" {
			errors = append(errors, "auth.ldap.attributeMapping.displayName is required when ldap is enabled "+
				"(can be same as username if no nickname field exists)")
		}
	}

	// Validate authentication logic: at least one login method must be enabled

	if !c.Auth.SSO.Enable && !c.Auth.LDAP.Enable && !c.Auth.Normal.AllowLogin {
		errors = append(errors, "at least one authentication method (LDAP, SSO or Normal Login) must be enabled")
	}

	// Validate authentication logic: normal register requires normal login
	if !c.Auth.Normal.AllowLogin && c.Auth.Normal.AllowRegister {
		errors = append(errors, "normal registration cannot be enabled when normal login is disabled")
	}

	if c.Auth.LDAP.Enable {
		switch c.Auth.LDAP.UID.Source {
		case UIDSourceLDAP:
			if c.Auth.LDAP.UID.LDAPAttribute.UID == "" {
				errors = append(errors, "auth.ldap.uid.ldapAttribute.uid is required when uid.source is 'ldap'")
			}
			if c.Auth.LDAP.UID.LDAPAttribute.GID == "" {
				errors = append(errors, "auth.ldap.uid.ldapAttribute.gid is required when uid.source is 'ldap'")
			}
		case UIDSourceRID:
			if c.Auth.LDAP.UID.RID.Offset <= 0 {
				errors = append(errors, "auth.ldap.uid.rid.offset must be positive when uid.source is 'rid'")
			}
		case UIDSourceExternal:
			// Deprecated source
			if c.Auth.LDAP.UID.ExternalService.URL == "" {
				errors = append(errors, "auth.ldap.uid.externalService.url is required when uid.source is 'external'")
			}
		case UIDSourceDefault, UIDSourceNone, "":
			// OK
		default:
			errors = append(errors, fmt.Sprintf("invalid auth.ldap.uid.source: %s", c.Auth.LDAP.UID.Source))
		}
	}

	if c.SchedulerPlugins.SEACS.Enable && c.SchedulerPlugins.SEACS.PredictionServiceAddress == "" {
		errors = append(errors, "schedulerPlugins.spjob.predictionServiceAddress is required when SEACS is enabled")
	}

	// Return validation errors if any
	if len(errors) > 0 {
		return fmt.Errorf("configuration validation failed:\n- %s", strings.Join(errors, "\n- "))
	}

	return nil
}

func (c *Config) validateRegistry() []string {
	var errors []string
	for i, host := range c.Registry.InternalRegistries {
		if !validRegistryHost(host) {
			errors = append(errors, fmt.Sprintf("registry.internalRegistries[%d] must be a host with an optional port (1-65535)", i))
		}
	}

	if c.Registry.Enable {
		if c.Registry.Harbor.Server == "" {
			errors = append(errors, "registry.harbor.server is required when registry is enabled")
		}
		if c.Registry.Harbor.User == "" {
			errors = append(errors, "registry.harbor.user is required when registry is enabled")
		}
		if c.Registry.Harbor.Password == "" {
			errors = append(errors, "registry.harbor.password is required when registry is enabled")
		}
		if c.Registry.BuildTools.Images.Buildx == "" {
			errors = append(errors, "registry.buildTools.images.buildx is required when registry is enabled")
		}
		if c.Registry.BuildTools.Images.Nerdctl == "" {
			errors = append(errors, "registry.buildTools.images.nerdctl is required when registry is enabled")
		}
		if c.Registry.BuildTools.Images.Envd == "" {
			errors = append(errors, "registry.buildTools.images.envd is required when registry is enabled")
		}
	}

	return errors
}

func validRegistryHost(host string) bool {
	u, err := url.Parse("https://" + host)
	if err != nil || u.Host != host || u.Hostname() == "" || strings.HasSuffix(host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return false
		}
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		return ip.Zone() == "" && ip.Is6() == strings.HasPrefix(host, "[")
	}
	return !strings.HasPrefix(host, "[") && len(validation.IsDNS1123Subdomain(strings.ToLower(u.Hostname()))) == 0
}

func isStorageQuotaProviderValid(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", "auto", "storageserver", "storage-server", "toolbox", "disabled":
		return true
	default:
		return false
	}
}

const (
	defaultStorageQuotaRookNamespace        = "rook-ceph"
	defaultStorageQuotaToolboxLabelSelector = "app=rook-ceph-tools"
	defaultStorageQuotaCephFSName           = "cephfs"
)

// UploadVerificationTimeout bounds one checksum and publication attempt.
func (c *Config) UploadVerificationTimeout() time.Duration {
	minutes := c.Storage.LargeFileUpload.VerificationTimeoutMinutes
	if minutes <= 0 {
		minutes = 120
	}
	return time.Duration(minutes) * time.Minute
}

func (c *Config) StorageQuotaRookNamespace() string {
	if value := strings.TrimSpace(c.Storage.Quota.RookNamespace); value != "" {
		return value
	}
	return defaultStorageQuotaRookNamespace
}

func (c *Config) StorageQuotaCephFSCSIDriver() string {
	if value := strings.TrimSpace(c.Storage.Quota.CephFSCSIDriver); value != "" {
		return value
	}
	return c.StorageQuotaRookNamespace() + ".cephfs.csi.ceph.com"
}

func (c *Config) StorageQuotaToolboxLabelSelector() string {
	if value := strings.TrimSpace(c.Storage.Quota.ToolboxLabelSelector); value != "" {
		return value
	}
	return defaultStorageQuotaToolboxLabelSelector
}

func (c *Config) StorageQuotaCephFSName() string {
	if value := strings.TrimSpace(c.Storage.Quota.CephFSName); value != "" {
		return value
	}
	return defaultStorageQuotaCephFSName
}

const ldapAliasMaxRunes = 6

// logConfigWarnings collects non-fatal configuration warnings and logs them once.
// Same pattern as ValidateConfig (errors): gather all items then output.
func (c *Config) logConfigWarnings() {
	var warnings []string

	if c.Auth.LDAP.Enable && c.Auth.LDAP.Alias != "" {
		if n := len([]rune(c.Auth.LDAP.Alias)); n > ldapAliasMaxRunes {
			warnings = append(warnings, fmt.Sprintf("auth.ldap.alias has %d characters (recommended ≤%d); "+
				"the UI appends suffixes like \"登录\" or \"统一身份认证\", so a short alias is recommended",
				n, ldapAliasMaxRunes))
		}
	}

	// LDAP UID external source deprecation warning
	if c.Auth.LDAP.Enable && c.Auth.LDAP.UID.Source == UIDSourceExternal {
		warnings = append(warnings, "auth.ldap.uid.source 'external' is deprecated and will be removed in the future; "+
			"it is recommended to use 'rid' source for direct calculation from LDAP objectSid")
	}

	if c.SMTP.Enable && c.SMTP.InsecureSkipVerify {
		warnings = append(warnings, "smtp.insecureSkipVerify is enabled; SMTP TLS certificate and hostname verification are disabled")
	}

	// Add more warning checks here, e.g.:
	// if c.SomeField > limit { warnings = append(warnings, "...") }

	if len(warnings) > 0 {
		klog.Warningf("Configuration warnings:\n- %s", strings.Join(warnings, "\n- "))
	}
}

// PrintConfig prints the configuration in a formatted and readable way, masking sensitive information
//
//nolint:gocyclo // The summary intentionally prints optional configuration sections independently.
func (c *Config) PrintConfig() {
	klog.Infof("Gin mode: %s", gin.Mode())
	klog.Info("=== Configuration Summary ===")

	// Basic configuration
	klog.Infof("Server: %s:%s", c.Host, c.Port)
	klog.Infof("Leader Election: %t", c.EnableLeaderElection)

	// Namespaces
	klog.Infof("Namespaces - Job: %s, Image: %s", c.Namespaces.Job, c.Namespaces.Image)

	// Prometheus
	if c.PrometheusAPI != "" {
		klog.Infof("Prometheus API: %s", c.PrometheusAPI)
	} else {
		klog.Info("Prometheus API: <not configured>")
	}

	// Database
	klog.Infof("Database: %s@%s:%s/%s (SSL: %s, TZ: %s)",
		c.Postgres.User, c.Postgres.Host, c.Postgres.Port, c.Postgres.DBName,
		c.Postgres.SSLMode, c.Postgres.TimeZone)

	// Storage
	klog.Infof("Storage PVC: RWX=%s", c.Storage.PVC.ReadWriteMany)
	if c.Storage.PVC.ReadOnlyMany != nil {
		klog.Infof("Storage PVC: ROX=%s", *c.Storage.PVC.ReadOnlyMany)
	}
	klog.Infof("Storage Prefixes: User=%s, Account=%s, Public=%s",
		c.Storage.Prefix.User, c.Storage.Prefix.Account, c.Storage.Prefix.Public)
	quotaEnabled := c.Storage.Quota.Enabled != nil && *c.Storage.Quota.Enabled
	quotaProvider := strings.TrimSpace(c.Storage.Quota.Provider)
	if quotaProvider == "" {
		quotaProvider = "auto"
	}
	klog.Infof("Storage Quota: Enabled=%t, Provider=%s", quotaEnabled, quotaProvider)
	if quotaEnabled {
		klog.Infof("Storage Quota Rook: Namespace=%s, CSI Driver=%s, Toolbox Selector=%s",
			c.StorageQuotaRookNamespace(),
			c.StorageQuotaCephFSCSIDriver(),
			c.StorageQuotaToolboxLabelSelector(),
		)
	}

	// Model Download
	if c.ModelDownload.Image != "" {
		klog.Infof("Model Download Image: %s", c.ModelDownload.Image)
	} else {
		klog.Info("Model Download Image: <default: ghcr.io/raids-lab/crater-model-downloader:v1.0.0>")
	}
	c.Tensorboard.logSummary()
	klog.Infof("Model Metadata Endpoints: HuggingFace=%d, ModelScope=%d",
		len(c.HuggingFaceMetadataEndpoints()), len(c.ModelScopeMetadataEndpoints()))

	// Secrets
	klog.Infof("TLS Secrets: %s, %s", c.Secrets.TLSSecretName, c.Secrets.TLSForwardSecretName)
	if c.Secrets.ImagePullSecretName != "" {
		klog.Infof("Image Pull Secret: %s", c.Secrets.ImagePullSecretName)
	}

	// Registry
	if c.Registry.Enable {
		klog.Infof("Registry: Enabled (Harbor: %s, User: %s)", c.Registry.Harbor.Server, c.Registry.Harbor.User)
		klog.Infof("Build Tools: Buildx=%s, Nerdctl=%s, Envd=%s",
			c.Registry.BuildTools.Images.Buildx, c.Registry.BuildTools.Images.Nerdctl, c.Registry.BuildTools.Images.Envd)
		if c.Registry.BuildTools.ProxyConfig.HTTPProxy != "" || c.Registry.BuildTools.ProxyConfig.HTTPSProxy != "" {
			klog.Infof("Build Proxy: HTTP=%s, HTTPS=%s, NoProxy=%s",
				c.Registry.BuildTools.ProxyConfig.HTTPProxy,
				c.Registry.BuildTools.ProxyConfig.HTTPSProxy,
				c.Registry.BuildTools.ProxyConfig.NoProxy)
		}
	} else {
		klog.Info("Registry: Disabled")
	}

	// SMTP
	if c.SMTP.Enable {
		klog.Infof("SMTP: Enabled (%s:%s, User: %s, Notify: %s)",
			c.SMTP.Host, c.SMTP.Port, c.SMTP.User, c.SMTP.Notify)
	} else {
		klog.Info("SMTP: Disabled")
	}

	// Authentication
	if c.Auth.LDAP.Enable {
		klog.Infof("LDAP Authentication: Enabled (Server: %s, BaseDN: %s)",
			c.Auth.LDAP.Server.Address, c.Auth.LDAP.Server.BaseDN)
		klog.Infof("LDAP UID Source: %s", c.Auth.LDAP.UID.Source)
		if c.Auth.LDAP.UID.Source == "external" {
			klog.Infof("LDAP External UID Service: %s", c.Auth.LDAP.UID.ExternalService.URL)
		}
	} else {
		klog.Info("LDAP Authentication: Disabled")
	}

	// Scheduler Plugins
	var enabledPlugins []string
	if c.SchedulerPlugins.EMIAS.Enable {
		pluginInfo := fmt.Sprintf("EMIAS(profiling: %t", c.SchedulerPlugins.EMIAS.EnableProfiling)
		if c.SchedulerPlugins.EMIAS.ProfilingTimeout > 0 {
			pluginInfo += fmt.Sprintf(", timeout: %ds", c.SchedulerPlugins.EMIAS.ProfilingTimeout)
		}
		pluginInfo += ")"
		enabledPlugins = append(enabledPlugins, pluginInfo)
	}
	if c.SchedulerPlugins.SEACS.Enable {
		pluginInfo := fmt.Sprintf("SEACS(prediction: %s)", c.SchedulerPlugins.SEACS.PredictionServiceAddress)
		enabledPlugins = append(enabledPlugins, pluginInfo)
	}

	if len(enabledPlugins) > 0 {
		klog.Infof("Scheduler Plugins: %s", strings.Join(enabledPlugins, ", "))
	} else {
		klog.Info("Scheduler Plugins: None enabled")
	}

	klog.Info("=== End Configuration Summary ===")
}

var (
	once   sync.Once
	config *Config
)

func GetConfig() *Config {
	once.Do(func() {
		config = initConfig()
	})
	return config
}

func IsDebugMode() bool {
	return gin.Mode() == gin.DebugMode
}

// initConfig initializes the configuration by reading the configuration file.
// If the environment is set to debug, it reads the debug-config.yaml file.
// Otherwise, it reads the config.yaml file from ConfigMap.
// It returns a pointer to the Config struct and an error if any occurred.
func initConfig() *Config {
	// 读取配置文件
	config := &Config{}
	var configPath string
	if IsDebugMode() {
		if os.Getenv("CRATER_DEBUG_CONFIG_PATH") != "" {
			configPath = os.Getenv("CRATER_DEBUG_CONFIG_PATH")
		} else {
			configPath = "./etc/debug-config.yaml"
		}
	} else {
		configPath = "/etc/config/config.yaml"
	}
	klog.Infof("Loading configuration from: %s", configPath)

	err := readConfig(configPath, config)
	if err != nil {
		klog.Fatalf("Failed to read config file: %v", err)
	}

	// Validate configuration
	if err := config.ValidateConfig(); err != nil {
		klog.Fatalf("Configuration validation failed: %v", err)
	}

	// Log configuration warnings (non-fatal, same collect-then-output pattern as errors)
	config.logConfigWarnings()

	// Print configuration summary
	config.PrintConfig()

	klog.Info("Configuration loaded and validated successfully")
	return config
}

func readConfig(filePath string, config *Config) error {
	// 读取 YAML 配置文件
	data, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	// 解析 YAML 数据到结构体
	err = yaml.Unmarshal(data, config)
	if err != nil {
		return err
	}
	return nil
}
