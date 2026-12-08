/// <reference types="vite/client" />

interface JeanWebBuildInfo {
  webBuildId: string
  appVersion: string
  gitSha?: string
  builtAt?: string
}

declare const __JEAN_WEB_BUILD_INFO__: JeanWebBuildInfo
