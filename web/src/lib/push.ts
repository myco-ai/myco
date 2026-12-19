// Private console-device registration; tokens are write-only.
export interface PushNotificationPrefs {
  enabled: boolean
  progress_too: boolean
  quiet_hours: boolean
  quiet_from: number
  quiet_to: number
  zone: string
  muted_targets: string[]
  // What an alert shows of a message (Hubs from v0.25.22): the start of it,
  // nothing, or (absent) the task's title.
  preview?: 'full' | 'none'
}
export interface PushDeviceRegistration {
  locale?: string
  workspace_id: string
  environment: 'sandbox' | 'production'
  alert_token?: string
  voip_token?: string
  call_mode?: 'off' | 'time_sensitive' | 'voip'
  notification_prefs: PushNotificationPrefs
}
export interface PushDeviceStatus {
  voip?: boolean
  supported: boolean
  configured: boolean
  // How a call reaches this device now; absent on older Hubs.
  call_delivery?: 'voip' | 'call_alert'
  // Apple refused its VoIP token: register again before calls are ready.
  call_reregister?: boolean
}
// Optional /v1/health fields; absent on older Hubs.
export interface PushHealth {
  ios_push?: boolean
  push_configured?: boolean
}

// APNs routing metadata. Project membership is an additional mute scope;
// page/target always keep the notice's canonical conversation.
export interface PushNoticeMetadata {
  agent_display_name?: string
  agent_name?: string
  notice_type?: string
  summary?: string
  kind: 'notice'
  workspace_id: string
  workspace: string
  page: string
  target: string
  notice_id: string
  message_id: string
  actor?: string
  project?: string
  // Devices with full previews: the start of the message; a question the
  // task still waits on can be answered from the notification (aps.category
  // MYCO_ASK) with a steer that names it.
  preview?: string
  task_id?: string
  question_id?: string
}

export interface PushCallMetadata {
  kind: 'call'
  call_id: string
  call_uuid: string
  agent: string
  agent_display_name: string
  agent_name: string
  reason?: string
  title_zh: string
  title_en: string
  body_zh: string
  body_en: string
  workspace_id: string
  workspace: string
  target: string
  page: string
}
