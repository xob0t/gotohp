export interface UploadSuccess {
  path: string
  mediaKey: string
}

export interface SkippedUploadResult {
  paths: string[]
  code: string
  reason: string
}

export interface UploadResults {
  success: UploadSuccess[]
  fail: string[]
  skipped: SkippedUploadResult[]
  warnings: SkippedUploadResult[]
}

export function describeUploadError(message: string): string {
  const status = /\bstatus (\d{3})\b/i.exec(message)?.[1]
  if (/no such host|name resolution|server misbehaving|lookup .*i\/o timeout/i.test(message)) {
    return 'DNS resolution failed. Retry when your connection can resolve Google Photos.'
  }
  if (status === '429') {
    return 'Google Photos rate limit reached. Wait before retrying and consider fewer upload threads.'
  }
  if (status === '409') {
    return 'Google Photos aborted the request (HTTP 409). Retry the failed item.'
  }
  if (status?.startsWith('5')) {
    return `Google Photos returned HTTP ${status}. Retry when the service recovers.`
  }
  if (status) {
    return `Google Photos rejected the request (HTTP ${status}). See the JSON results for details.`
  }
  return message.replace(/\p{Cc}+/gu, ' ').trim() || 'Upload failed.'
}

export interface UploadResultEvent {
  MediaKey: string
  IsError: boolean
  Skipped: boolean
  ErrorMessage: string
  SkipCode: string
  SkipReason: string
  Path: string
  Paths: string[]
}

export function recordUploadResult(results: UploadResults, event: UploadResultEvent): number {
  if (event.IsError) {
    results.fail.push(event.ErrorMessage ? `${event.Path}: ${event.ErrorMessage}` : event.Path)
    return 1
  }

  if (event.Skipped) {
    const paths = event.Paths?.length ? event.Paths : [event.Path]
    results.skipped.push({
      paths: paths.filter(Boolean),
      code: event.SkipCode || 'skipped',
      reason: event.SkipReason || 'Skipped by upload policy',
    })
    return 1
  }

  results.success.push({ path: event.Path, mediaKey: event.MediaKey })
  return 1
}
