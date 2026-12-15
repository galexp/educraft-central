export function shellQuote(value: string): string;
export function deploymentVariables(values: Record<string, string>): string;
export function buildRuntimeUpgradeCommand(project: string, compose: string): string;
export const recoveryGuidance: { title: string; text: string }[];
