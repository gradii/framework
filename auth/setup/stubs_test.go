package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStubs(t *testing.T) {
	stubs := Stubs{}

	config := stubs.Config("config", "goravel/app/facades", "facades")
	assert.Contains(t, config, "package config")
	assert.Contains(t, config, `"goravel/app/facades"`)

	authFacade := stubs.AuthFacade("facades")
	assert.Contains(t, authFacade, "package facades")
	assert.Contains(t, authFacade, "func Auth(ctx ...http.Context) auth.Auth")

	gateFacade := stubs.GateFacade("facades")
	assert.Contains(t, gateFacade, "package facades")
	assert.Contains(t, gateFacade, `"github.com/gradii/framework/contracts/auth/access"`)
	assert.NotContains(t, gateFacade, `"github.com/gradii/framework/contracts/http"`)
	assert.Contains(t, gateFacade, "func Gate() access.Gate")
}
