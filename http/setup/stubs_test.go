package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStubs(t *testing.T) {
	stubs := Stubs{}

	config := stubs.HttpConfig("config", "goravel/app/facades", "facades")
	assert.Contains(t, config, "package config")
	assert.Contains(t, config, `"goravel/app/facades"`)
	assert.Contains(t, config, `config := facades.Config()`)

	httpFacade := stubs.HttpFacade("facades")
	assert.Contains(t, httpFacade, "package facades")
	assert.Contains(t, httpFacade, "func Http() client.Factory")

	rateLimiterFacade := stubs.RateLimiterFacade("facades")
	assert.Contains(t, rateLimiterFacade, "package facades")
	assert.Contains(t, rateLimiterFacade, "func RateLimiter() http.RateLimiter")
}
