package inference

import (
	"context"

	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/pkg/extender"
	"github.com/raids-lab/crater/pkg/monitor"
)

type Options struct {
	Client        client.Client
	APIReader     client.Reader
	DB            *query.Query
	KubeClient    kubernetes.Interface
	ConfigService *service.ConfigService
	AdmissionBans *service.UserBanService
	WithAdmission func(context.Context, uint, uint, func() error) error
	Billing       *service.BillingService
	Quota         *service.QueueQuotaService
	Namespace     string
	Metrics       monitor.PrometheusInterface
	QueueWarnings *extender.QueueWarnings
}
type Service struct {
	gateway       *Gateway
	client        client.Client
	apiReader     client.Reader
	db            *query.Query
	kubeClient    kubernetes.Interface
	configService *service.ConfigService
	admissionBans *service.UserBanService
	withAdmission func(context.Context, uint, uint, func() error) error
	billing       *service.BillingService
	quota         *service.QueueQuotaService
	namespace     string
	metrics       monitor.PrometheusInterface
	queueWarnings *extender.QueueWarnings
}

func New(o *Options) *Service {
	return &Service{
		gateway:       newGateway(),
		client:        o.Client,
		apiReader:     o.APIReader,
		db:            o.DB,
		kubeClient:    o.KubeClient,
		configService: o.ConfigService,
		admissionBans: o.AdmissionBans,
		withAdmission: o.WithAdmission,
		billing:       o.Billing,
		quota:         o.Quota,
		namespace:     o.Namespace,
		metrics:       o.Metrics,
		queueWarnings: o.QueueWarnings,
	}
}

// reader reads current deployment identity and authorization from the API server.
func (s *Service) reader() client.Reader {
	if s.apiReader != nil {
		return s.apiReader
	}
	return s.client
}
