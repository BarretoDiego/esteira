#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

fn main() {
    selfstream_desktop::run(
        selfstream_desktop::AppSpec {
            slug: "esteira",
            legacy_scheme: None,
            display_name: "Esteira",
            gateway_port: 48580, // 40000 + 8580
            api_prefixes: &["/v1/"],
            background: false,
        },
        tauri::generate_context!(),
    );
}
