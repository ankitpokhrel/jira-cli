package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
)

// filePerm is the permission used for downloaded attachment files.
const filePerm = 0o644

// UploadAttachment uploads a file to an issue using the v3 endpoint.
func (c *Client) UploadAttachment(key, filePath string) ([]*Attachment, error) {
	return c.uploadAttachment(key, filePath, apiVersion3)
}

// UploadAttachmentV2 uploads a file to an issue using the v2 endpoint.
func (c *Client) UploadAttachmentV2(key, filePath string) ([]*Attachment, error) {
	return c.uploadAttachment(key, filePath, apiVersion2)
}

func (c *Client) uploadAttachment(key, filePath, ver string) ([]*Attachment, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	// shortcut: buffers the whole file into memory; switch to a streaming
	// io.Reader-based request if multi-GB uploads become a real case.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	part, err := mw.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		return nil, err
	}
	if _, err = io.Copy(part, file); err != nil {
		return nil, err
	}
	if err = mw.Close(); err != nil {
		return nil, err
	}

	path := fmt.Sprintf("/issue/%s/attachments", key)
	headers := Header{
		"X-Atlassian-Token": "no-check",
		"Content-Type":      mw.FormDataContentType(),
	}

	var res *http.Response
	switch ver {
	case apiVersion2:
		res, err = c.PostV2(context.Background(), path, buf.Bytes(), headers)
	default:
		res, err = c.Post(context.Background(), path, buf.Bytes(), headers)
	}
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, ErrEmptyResponse
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		return nil, formatUnexpectedResponse(res)
	}

	var out []*Attachment
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// DownloadAttachment downloads an attachment from its content URL to destPath.
func (c *Client) DownloadAttachment(contentURL, destPath string) error {
	res, err := c.request(context.Background(), http.MethodGet, contentURL, nil, nil)
	if err != nil {
		return err
	}
	if res == nil {
		return ErrEmptyResponse
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		return formatUnexpectedResponse(res)
	}

	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, filePerm)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()

	_, err = io.Copy(out, res.Body)
	return err
}

// DeleteAttachment removes an attachment using the v3 endpoint.
func (c *Client) DeleteAttachment(id string) error {
	return c.deleteAttachment(id, apiVersion3)
}

// DeleteAttachmentV2 removes an attachment using the v2 endpoint.
func (c *Client) DeleteAttachmentV2(id string) error {
	return c.deleteAttachment(id, apiVersion2)
}

func (c *Client) deleteAttachment(id, ver string) error {
	path := fmt.Sprintf("/attachment/%s", id)

	var (
		res *http.Response
		err error
	)
	switch ver {
	case apiVersion2:
		res, err = c.DeleteV2(context.Background(), path, nil)
	default:
		res, err = c.Delete(context.Background(), path, nil)
	}
	if err != nil {
		return err
	}
	if res == nil {
		return ErrEmptyResponse
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusNoContent {
		return formatUnexpectedResponse(res)
	}
	return nil
}
