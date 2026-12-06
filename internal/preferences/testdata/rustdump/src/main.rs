use std::hash::{Hash, Hasher};

const CLIENT_ONLY: &[&str] = &["theme","terminal","terminal_renderer","terminal_font","terminal_font_size","terminal_font_custom","editor","open_in","ui_font_size","chat_font_size","ui_font","chat_font","font_weight","keybindings","applied_keybinding_migrations","syntax_theme_dark","syntax_theme_light","file_edit_mode","waiting_sound","review_sound","web_access_sounds_enabled","desktop_notifications_enabled","debug_mode_enabled","has_seen_feature_tour","has_seen_external_display_zoom_tip","zoom_level","mobile_zoom_level","sync_zoom_levels","window_vibrancy","finished_session_animation_enabled","terminal_background","terminal_background_custom"];

fn hash(s: &str) -> u64 {
    let mut h = std::collections::hash_map::DefaultHasher::new();
    s.hash(&mut h);
    h.finish()
}

#[tokio::main]
async fn main() {
    let args: Vec<String> = std::env::args().collect();
    let which = args.get(1).cloned().unwrap_or_default();
    match which.as_str() {
        "prefs" => println!("{}", serde_json::to_string_pretty(&jean_core::AppPreferences::default()).unwrap()),
        "prefs-file" => {
            let s = std::fs::read_to_string(&args[2]).unwrap();
            match serde_json::from_str::<jean_core::AppPreferences>(&s) {
                Ok(p) => println!("{}", serde_json::to_string_pretty(&p).unwrap()),
                Err(e) => println!("ERROR: {e}"),
            }
        }
        "ui" => println!("{}", serde_json::to_string_pretty(&jean_core::UIState::default()).unwrap()),
        "ui-file" => {
            let s = std::fs::read_to_string(&args[2]).unwrap();
            match serde_json::from_str::<jean_core::UIState>(&s) {
                Ok(p) => println!("{}", serde_json::to_string_pretty(&p).unwrap()),
                Err(e) => println!("ERROR: {e}"),
            }
        }
        "caps" => println!("{}", serde_json::to_string_pretty(&jean_core::get_server_capabilities().await.unwrap()).unwrap()),
        "revision" => {
            let mut value = serde_json::to_value(jean_core::AppPreferences::default()).unwrap();
            let o = value.as_object_mut().unwrap();
            for k in CLIENT_ONLY { o.remove(*k); }
            for key in ["linear_api_key","plane_api_key","sentry_auth_token","http_server_token"] {
                let configured = o.get(key).is_some_and(|v| v.as_str().is_some_and(|s| !s.is_empty()));
                o.remove(key);
                o.insert(format!("{key}_configured"), serde_json::Value::Bool(configured));
            }
            println!("{}", hash(&value.to_string()));
        }
        "hash" => println!("{}", hash(&args[2])),
        _ => eprintln!("usage"),
    }
}
