package api

import "strconv"

type AdminUser struct {
	ID           uint           `json:"id,omitempty"`
	Name         string         `json:"name"`
	Nickname     string         `json:"nickname,omitempty"`
	Role         uint8          `json:"role,omitempty"`
	Status       uint8          `json:"status,omitempty"`
	ExtraBalance *float64       `json:"extraBalance,omitempty"`
	Space        string         `json:"space,omitempty"`
	Attributes   *UserAttribute `json:"attributes,omitempty"`
}

func (c *Client) ListAdminUsers(options *ListOptions, role, status uint8) (Page[AdminUser], error) {
	params := map[string]string{"sort": "-id"}
	if role != 0 {
		params["role"] = strconv.Itoa(int(role))
	}
	if status != 0 {
		params["status"] = strconv.Itoa(int(status))
	}
	page, err := fetchResourceList(c, AdminUsersPrefix, params, options, func(user AdminUser) uint { return user.ID }, "")
	if err == nil && page.Items == nil {
		return Page[AdminUser]{}, page.validationError("invalid user list: expected an array")
	}
	return page, err
}

func (c *Client) ListBaseUsers() ([]AdminUser, error) {
	var result Response[[]AdminUser]
	resp, err := c.httpClient.R().
		SetSuccessResult(&result).
		SetErrorResult(&result).
		Get(AdminUsersPrefix + "/baseinfo")
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return nil, err
	}
	return result.Data, nil
}
