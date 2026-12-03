/*
 * Copyright 2025 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package infra

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/RanFeng/ilog"
	"github.com/mark3labs/mcp-go/client"
	mcptransport "github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/cloudwego/eino-examples/flow/agent/deer-go/conf"
)

const (
	transportStdio = "stdio"
	transportSSE   = "sse"
)

var MCPServer map[string]client.MCPClient

func InitMCP() {
	var err error
	MCPServer, err = CreateMCPClients()
	if err != nil {
		panic(err)
	}
}

func CreateMCPClients() (map[string]client.MCPClient, error) {
	clients := make(map[string]client.MCPClient)

	for name, server := range conf.Config.MCP.Servers {
		transportType := transportStdio
		if strings.TrimSpace(server.URL) != "" {
			transportType = transportSSE
		}

		var mcpClient client.MCPClient
		var err error
		ilog.EventInfo(context.Background(), "load mcp client", name, transportType)

		if transportType == transportSSE {
			options := []mcptransport.ClientOption{}
			if server.Headers != nil {
				headers := make(map[string]string)
				for _, header := range server.Headers {
					parts := strings.SplitN(header, ":", 2)
					if len(parts) == 2 {
						headers[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
					}
				}
				options = append(options, client.WithHeaders(headers))
			}

			sseClient, sseErr := client.NewSSEMCPClient(server.URL, options...)
			if sseErr == nil {
				sseErr = sseClient.Start(context.Background())
				mcpClient = sseClient
			}
			err = sseErr
		} else {
			if strings.TrimSpace(server.Command) == "" {
				return nil, fmt.Errorf("mcp server %s: either url or command is required", name)
			}
			var env []string
			for k, v := range server.Env {
				env = append(env, fmt.Sprintf("%s=%s", k, v))
			}
			mcpClient, err = client.NewStdioMCPClient(server.Command, env, server.Args...)
		}
		if err != nil {
			for _, c := range clients {
				_ = c.Close()
			}
			return nil, fmt.Errorf("failed to create MCP client for %s: %w", name, err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		ilog.EventInfo(ctx, "Initializing server...", "name", name)
		initRequest := mcp.InitializeRequest{}
		initRequest.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initRequest.Params.ClientInfo = mcp.Implementation{
			Name:    "deer-go",
			Version: "0.1.0",
		}
		initRequest.Params.Capabilities = mcp.ClientCapabilities{}

		_, err = mcpClient.Initialize(ctx, initRequest)
		cancel()
		if err != nil {
			_ = mcpClient.Close()
			for _, c := range clients {
				_ = c.Close()
			}
			return nil, fmt.Errorf("failed to initialize MCP client for %s: %w", name, err)
		}

		clients[name] = mcpClient
	}

	return clients, nil
}
