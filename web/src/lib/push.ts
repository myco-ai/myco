// Private console-device registration; tokens are write-only.
export interface PushNotificationPrefs {
  enabled: boolean
  progress_too: boolean
  quiet_hours: boolean
  quiet_from: number
  quiet_to: number
  zone: string
  muted_targets: string[]
}
export interface PushDeviceRegistration {
  workspace_id: string
  environment: 'sandbox' | 'production'
  alert_token?: string
  voip_token?: string
  call_mode?: 'off' | 'time_sensitive'
  notification_prefs: PushNotificationPrefs
}
export interface PushDeviceStatus {
  supported: boolean
  configured: boolean
}
// Optional /v1/health fields; absent on older Hubs.
export interface PushHealth {
  ios_push?: boolean
  push_configured?: boolean
}

// APNs routing metadata. Project membership is an additional mute scope;
// page/target always keep the notice's canonical conversation.
export interface PushNoticeMetadata {
  kind: 'notice'
  workspace_id: string
  workspace: string
  page: string
  target: string
  notice_id: string
  message_id: string
  actor?: string
  project?: string
}
