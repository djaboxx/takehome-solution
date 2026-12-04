package main

import (
	"fmt"
	"net/url"
	"strconv"
)

func parseServerURL(urlStr string) (host string, port int, err error) {
	u, err := url.Parse(urlStr)
	if err != nil {
		return "", 0, err
	}

	host = u.Hostname()
	if host == "" {
		host = "localhost"
	}

	portStr := u.Port()
	if portStr == "" {
		if u.Scheme == "https" {
			port = 443
		} else {
			port = 80
		}
	} else {
		port, err = strconv.Atoi(portStr)
		if err != nil {
			return "", 0, fmt.Errorf("invalid port: %s", portStr)
		}
	}

	return host, port, nil
}
