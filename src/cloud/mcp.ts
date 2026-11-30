import { request } from './bridge';
export interface MCPTool { name: string; description: string; inputSchema: unknown }
export interface MCPServer {
  id: string; name: string; url: string; transport: 'streamable-http' | 'sse'; enabled: boolean; default: boolean;
  version: string; modifiedAt: number; hasHeaders: boolean; headerNames?: string[]; tools: MCPTool[]; checkedAt?: number;
}
export interface MCPActivity { id: string; server: string; tool?: string; status: 'connecting' | 'ready' | 'running' | 'done' | 'error'; text: string }
export const mcpServers = () => request<{ servers: MCPServer[] }>('/api/ai/mcp');
export const saveMCP = (input: Partial<MCPServer> & { headers?: Record<string, string> }) => request<MCPServer>('/api/ai/mcp' + (input.id ? '/' + input.id : ''), input.id ? 'PUT' : 'POST', input);
export const testMCP = (id: string) => request<{ connected: boolean; tools: MCPTool[] }>('/api/ai/mcp/' + id + '/test', 'POST', {});
export const removeMCP = (server: MCPServer) => request('/api/ai/mcp/' + server.id, 'DELETE', { version: server.version });
export const context7Preset = { name: 'Context7', url: 'https://mcp.context7.com/mcp', transport: 'streamable-http' as const, enabled: true, default: false };
