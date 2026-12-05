package api

import "time"

// QueuedJob is a job in the platform's queue snapshot.
type QueuedJob struct {
	Name      string       `json:"name"`
	JobName   string       `json:"jobName"`
	JobType   string       `json:"jobType"`
	AccountID uint         `json:"accountId"`
	Account   string       `json:"account"`
	UserInfo  UserInfo     `json:"userInfo"`
	Resources ResourceList `json:"resources"`
	CreatedAt time.Time    `json:"createdAt"`
	Phase     string       `json:"phase"`
	Reason    string       `json:"reason,omitempty"`
}

// JobQueueSnapshot is the set of queued jobs observed by the platform at one time.
type JobQueueSnapshot struct {
	ObservedAt       time.Time   `json:"observedAt"`
	Jobs             []QueuedJob `json:"jobs"`
	ReasonsAvailable bool        `json:"reasonsAvailable"`
}

// GetJobQueue reads the active account's queue, optionally limited to the caller.
func (c *Client) GetJobQueue(mine bool) (JobQueueSnapshot, error) {
	params := map[string]string{}
	if mine {
		params["mine"] = "true"
	}
	return c.getJobQueue(VCJobsPrefix+"/queue", params)
}

// GetAdminJobQueue reads the platform-wide queue using the administrator route.
func (c *Client) GetAdminJobQueue() (JobQueueSnapshot, error) {
	return c.getJobQueue(AdminVCJobsPrefix+"/queue", nil)
}

func (c *Client) getJobQueue(path string, params map[string]string) (JobQueueSnapshot, error) {
	var result Response[struct {
		ObservedAt       time.Time   `json:"observedAt"`
		Jobs             []QueuedJob `json:"jobs"`
		ReasonsAvailable *bool       `json:"reasonsAvailable"`
	}]
	resp, err := c.httpClient.R().
		SetQueryParams(params).
		SetSuccessResult(&result).
		SetErrorResult(&result).
		Get(path)
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return JobQueueSnapshot{}, err
	}
	data := result.Data
	var missingField string
	switch {
	case data.ObservedAt.IsZero():
		missingField = "observedAt"
	case data.Jobs == nil:
		missingField = "jobs"
	case data.ReasonsAvailable == nil:
		missingField = "reasonsAvailable"
	default:
		return JobQueueSnapshot{
			ObservedAt:       data.ObservedAt,
			Jobs:             data.Jobs,
			ReasonsAvailable: *data.ReasonsAvailable,
		}, nil
	}
	return JobQueueSnapshot{}, &RequestError{
		HTTPStatus: resp.GetStatusCode(),
		Msg:        "job queue response is missing " + missingField,
	}
}
