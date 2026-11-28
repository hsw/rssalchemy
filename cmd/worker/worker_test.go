package main

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeProcessor struct {
	extractErr error
}

func (p fakeProcessor) Extract(models.Task) (*models.TaskResult, error) {
	if p.extractErr != nil {
		return nil, p.extractErr
	}
	return &models.TaskResult{Title: "feed"}, nil
}

func (p fakeProcessor) Screenshot(models.Task) (*models.ScreenshotTaskResult, error) {
	return &models.ScreenshotTaskResult{Image: []byte("png")}, nil
}

func taskJSON(t *testing.T, task models.Task) []byte {
	t.Helper()
	b, err := json.Marshal(task)
	require.NoError(t, err)
	return b
}

func TestProcessTask(t *testing.T) {
	extract := models.Task{TaskType: models.TaskTypeExtract, URL: "https://example.com"}
	key, res, err := processTask(fakeProcessor{}, taskJSON(t, extract))
	require.NoError(t, err)
	assert.Equal(t, extract.CacheKey(), key)
	assert.JSONEq(t, `{"Title":"feed","Items":null,"Icon":""}`, string(res))

	shot := models.Task{TaskType: models.TaskTypePageScreenshot, URL: "https://example.com"}
	key, res, err = processTask(fakeProcessor{}, taskJSON(t, shot))
	require.NoError(t, err)
	assert.Equal(t, shot.CacheKey(), key)
	var shotRes models.ScreenshotTaskResult
	require.NoError(t, json.Unmarshal(res, &shotRes))
	assert.Equal(t, []byte("png"), shotRes.Image)
}

func TestProcessTask_Errors(t *testing.T) {
	_, _, err := processTask(fakeProcessor{}, taskJSON(t, models.Task{TaskType: "evil", URL: "https://example.com"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown task type")

	_, _, err = processTask(fakeProcessor{}, []byte("not json"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal task")

	_, _, err = processTask(fakeProcessor{extractErr: errors.New("no posts on page")}, taskJSON(t, models.Task{TaskType: models.TaskTypeExtract}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no posts on page")
}
