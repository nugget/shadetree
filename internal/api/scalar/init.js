Scalar.createApiReference('#app', {
  url: '/api/v1/openapi.json',
  defaultHttpClient: { targetKey: 'shell', clientKey: 'curl' },
  persistAuth: false,
  persistSelectedClient: false,
  agent: { disabled: true },
  hideOpenInAiLinks: true,
  hideClientButton: true,
  showDeveloperTools: 'never',
  telemetry: false,
})
