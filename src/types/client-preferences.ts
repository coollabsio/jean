import type { AppPreferences } from './preferences'

export const CLIENT_PREFERENCE_KEYS = [
  'theme',
  'terminal',
  'terminal_renderer',
  'terminal_font',
  'terminal_font_size',
  'terminal_font_custom',
  'editor',
  'open_in',
  'ui_font_size',
  'chat_font_size',
  'ui_font',
  'chat_font',
  'font_weight',
  'keybindings',
  'applied_keybinding_migrations',
  'syntax_theme_dark',
  'syntax_theme_light',
  'file_edit_mode',
  'waiting_sound',
  'review_sound',
  'web_access_sounds_enabled',
  'desktop_notifications_enabled',
  'push_hide_session_names',
  'push_muted_kinds',
  'push_away_minutes',
  'debug_mode_enabled',
  'has_seen_feature_tour',
  'has_seen_external_display_zoom_tip',
  'zoom_level',
  'mobile_zoom_level',
  'sync_zoom_levels',
  'window_vibrancy',
  'finished_session_animation_enabled',
  'terminal_background',
  'terminal_background_custom',
  'custom_themes',
  'custom_theme',
] as const satisfies readonly (keyof AppPreferences)[]

export type ClientPreferenceKey = (typeof CLIENT_PREFERENCE_KEYS)[number]

export type ClientPreferences = Pick<AppPreferences, ClientPreferenceKey> & {
  schema_version: 1
}
