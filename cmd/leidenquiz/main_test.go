package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidate(t *testing.T) {
	ok := serveConfig{baseURL: "https://quiz.example/", tsKeyPath: "/run/key"}

	got, err := ok.validate()
	require.NoError(t, err)
	require.Equal(t, "https://quiz.example", got.baseURL)

	dev, err := serveConfig{dev: true, listenAddr: "127.0.0.1:56670", umamiSiteID: "x", umamiURL: "https://u.example/"}.validate()
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:56670", dev.baseURL)
	require.Empty(t, dev.umamiURL, "dev never counts visits")

	for name, c := range map[string]serveConfig{
		"dev on all interfaces": {dev: true, listenAddr: "0.0.0.0:56670"},
		"http base":             {baseURL: "http://quiz.example", tsKeyPath: "k"},
		"base with path":        {baseURL: "https://quiz.example/quiz", tsKeyPath: "k"},
		"no key":                {baseURL: "https://quiz.example"},
		"umami half":            {baseURL: "https://quiz.example", tsKeyPath: "k", umamiSiteID: "x"},
		"umami http":            {baseURL: "https://quiz.example", tsKeyPath: "k", umamiSiteID: "x", umamiURL: "http://u.example"},
		"base userinfo":         {baseURL: "https://me:pw@quiz.example", tsKeyPath: "k"},
		"base query":            {baseURL: "https://quiz.example?ref=x", tsKeyPath: "k"},
		"base fragment":         {baseURL: "https://quiz.example#x", tsKeyPath: "k"},
		"base no host":          {baseURL: "https://:443", tsKeyPath: "k"},
		"umami fragment":        {baseURL: "https://quiz.example", tsKeyPath: "k", umamiSiteID: "x", umamiURL: "https://u.example#"},
		"dev with a key":        {dev: true, listenAddr: "127.0.0.1:56670", tsKeyPath: "k"},
		"dev public base":       {dev: true, listenAddr: "127.0.0.1:56670", baseURL: "https://quiz.example"},
	} {
		_, err := c.validate()
		require.Error(t, err, name)
	}
}
