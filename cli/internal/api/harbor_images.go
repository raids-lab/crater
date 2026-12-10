// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package api

import "time"

const harborImagesPath = ImagesPrefix + "/harbor/images"

type HarborVersionTarget struct {
	Repository string `json:"repository"`
	Digest     string `json:"digest"`
}

type HarborImageRegistration struct {
	ID          uint     `json:"id"`
	ImageLink   string   `json:"imageLink"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

type HarborImage struct {
	HarborVersionTarget
	Tags          []string                  `json:"tags"`
	Size          int64                     `json:"size"`
	PushedAt      time.Time                 `json:"pushedAt"`
	Architectures []string                  `json:"architectures,omitempty"`
	Source        string                    `json:"source"`
	Registrations []HarborImageRegistration `json:"registrations,omitempty"`
}

type HarborImageList struct {
	Registry string        `json:"registry"`
	Project  string        `json:"project"`
	Images   []HarborImage `json:"images"`
}

func (c *Client) ListHarborImages() (*HarborImageList, error) {
	var result Response[HarborImageList]
	if err := c.get(harborImagesPath, nil, &result); err != nil {
		return nil, err
	}
	return &result.Data, nil
}

func (c *Client) DeleteHarborVersion(target HarborVersionTarget) (string, error) {
	payload := struct {
		HarborVersionTarget
		Action string `json:"action"`
	}{target, "version"}
	var result Response[string]
	response, err := c.httpClient.R().SetBody(payload).
		SetSuccessResult(&result).SetErrorResult(&result).Delete(harborImagesPath)
	if err != nil {
		return "", &NetworkError{Cause: err}
	}
	if err := errorFromResponse(response, result.Code, result.Message); err != nil {
		return "", err
	}
	return result.Data, nil
}
