use std::io::Write as _;

fn main() {
    fern::Dispatch::new()
        .level(if cfg!(debug_assertions) {
            log::LevelFilter::Debug
        } else {
            log::LevelFilter::Info
        })
        .level_for("reqwest", log::LevelFilter::Warn)
        .format(|out, message, record| {
            out.finish(format_args!(
                "[{} {}] {}",
                record.level(),
                record.target(),
                message
            ))
        })
        .chain(std::io::stderr())
        .apply()
        .expect("failed to initialize Jean server logging");

    // Product version for self-update / --version must be jean-server's, not jean-core's.
    jean_core::set_app_version(env!("CARGO_PKG_VERSION"));
    std::env::set_var("JEAN_HEADLESS", "1");
    let runtime = jean_core::build_tokio_runtime().expect("failed to create Jean server runtime");
    if let Err(error) = runtime.block_on(jean_core::run_server()) {
        // eprintln! panics if stderr is closed, which aborts under
        // `panic = "abort"` (issue #894). Ignore the write error instead.
        let _ = writeln!(std::io::stderr(), "Jean server failed: {error}");
        std::process::exit(1);
    }
}
