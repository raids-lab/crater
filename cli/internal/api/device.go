package api

import (
	"context"
	"net/http"
	"regexp"

	"github.com/imroc/req/v3"
)

type DeviceChallenge struct {
	DeviceCode string `json:"deviceCode"`
	UserCode   string `json:"userCode"`
	ExpiresIn  int    `json:"expiresIn"`
}

var deviceUserCode = regexp.MustCompile(`^[A-HJ-NP-Z2-9]{4}-[A-HJ-NP-Z2-9]{4}$`)

func (c *Client) StartDeviceLogin(ctx context.Context) (*DeviceChallenge, error) {
	var result Response[DeviceChallenge]
	c.httpClient.SetRedirectPolicy(req.NoRedirectPolicy())
	resp, err := c.httpClient.R().SetContext(ctx).SetSuccessResult(&result).SetErrorResult(&result).Post(DeviceStartPath)
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return nil, err
	}
	if !deviceUserCode.MatchString(result.Data.UserCode) || len(result.Data.DeviceCode) != 64 || result.Data.ExpiresIn <= 0 {
		return nil, &RequestError{HTTPStatus: resp.GetStatusCode(), Msg: "invalid device authorization response"}
	}
	return &result.Data, nil
}

// A pending device never has credentials.
func (c *Client) PollDeviceLogin(ctx context.Context, secret string) (*LoginResp, error) {
	var result Response[struct {
		LoginResp
		Pending bool `json:"pending"`
	}]
	resp, err := c.httpClient.R().SetContext(ctx).SetBody(map[string]string{"deviceCode": secret}).
		SetSuccessResult(&result).SetErrorResult(&result).Post(DevicePollPath)
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return nil, err
	}
	if resp.GetStatusCode() == http.StatusAccepted && result.Data.Pending {
		return nil, nil
	}
	if result.Data.User.Name == "" || result.Data.AccessToken == "" || result.Data.RefreshToken == "" {
		return nil, &RequestError{HTTPStatus: resp.GetStatusCode(), Msg: "invalid device session"}
	}
	return &result.Data.LoginResp, nil
}
