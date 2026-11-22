import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';
import { isDeepStrictEqual } from 'node:util';

const workspaceRef = 'urn:warigari:schema:common:1#/$defs/workspaceId';
// These commands can target either a global sync plan or a workspace plan.
const optionalWorkspace = new Set(['plan.show', 'plan.resolve', 'plan.apply', 'plan.cancel']);

export function requestSchema(catalog) {
  const commands = catalog.commands.filter(command => command.transports.includes('http'));
  return {
    $schema: 'https://json-schema.org/draft/2020-12/schema',
    $id: 'urn:warigari:schema:request:1',
    title: 'Warigari request v1',
    type: 'object',
    additionalProperties: false,
    properties: {
      apiVersion: { const: 1 },
      requestId: { $ref: 'urn:warigari:schema:common:1#/$defs/requestId' },
      command: { enum: commands.map(command => command.id) },
      workspaceId: { $ref: workspaceRef },
      mode: { enum: ['execute', 'plan', 'dry-run'] },
      arguments: { type: 'object' }
    },
    required: ['apiVersion', 'requestId', 'command', 'mode', 'arguments'],
    oneOf: commands.map(command => {
      const properties = {
        command: { const: command.id },
        arguments: command.argumentsSchema,
        mode: { enum: command.requestModes }
      };
      switch (command.scope) {
        case 'workspace':
          return {
            type: 'object',
            properties: { ...properties, workspaceId: {} },
            required: ['workspaceId']
          };
        case 'global': {
          const branch = { type: 'object', properties };
          if (!optionalWorkspace.has(command.id)) {
            branch.not = { type: 'object', properties: { workspaceId: {} }, required: ['workspaceId'] };
          }
          return branch;
        }
        default:
          throw new Error(`Unknown request scope for ${command.id}: ${command.scope}`);
      }
    })
  };
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  const catalog = JSON.parse(readFileSync(new URL('../contracts/commands.json', import.meta.url), 'utf8'));
  const schema = requestSchema(catalog);
  const output = new URL('../contracts/schemas/request.schema.json', import.meta.url);
  const current = existsSync(output) ? JSON.parse(readFileSync(output, 'utf8')) : null;
  if (!isDeepStrictEqual(schema, current)) {
    writeFileSync(output, JSON.stringify(schema, null, 2) + '\n');
  }
}
