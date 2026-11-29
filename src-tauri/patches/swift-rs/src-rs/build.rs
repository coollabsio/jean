#![allow(dead_code)]
use std::{collections::HashMap, env, fmt::Display, path::Path, path::PathBuf, process::Command};

use serde::Deserialize;

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct SwiftTarget {
    triple: String,
    unversioned_triple: String,
    module_triple: String,
    //pub swift_runtime_compatibility_version: String,
    #[serde(rename = "librariesRequireRPath")]
    libraries_require_rpath: bool,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct SwiftPaths {
    runtime_library_paths: Vec<String>,
    runtime_library_import_paths: Vec<String>,
    runtime_resource_path: String,
}

#[derive(Deserialize)]
struct SwiftEnv {
    target: SwiftTarget,
    paths: SwiftPaths,
}

impl SwiftEnv {
    fn new(minimum_macos_version: &str, minimum_ios_version: Option<&str>) -> Self {
        let rust_target = RustTarget::from_env();
        let target = rust_target.swift_target_triple(minimum_macos_version, minimum_ios_version);

        let swift_target_info_str = Command::new("swift")
            .args(["-target", &target, "-print-target-info"])
            .output()
            .unwrap()
            .stdout;

        serde_json::from_slice(&swift_target_info_str).unwrap()
    }
}

#[allow(clippy::upper_case_acronyms)]
enum RustTargetOS {
    MacOS,
    IOS,
}

impl RustTargetOS {
    fn from_env() -> Self {
        match env::var("CARGO_CFG_TARGET_OS").unwrap().as_str() {
            "macos" => RustTargetOS::MacOS,
            "ios" => RustTargetOS::IOS,
            _ => panic!("unexpected target operating system"),
        }
    }

    fn to_swift(&self) -> &'static str {
        match self {
            Self::MacOS => "macosx",
            Self::IOS => "ios",
        }
    }
}

impl Display for RustTargetOS {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::MacOS => write!(f, "macos"),
            Self::IOS => write!(f, "ios"),
        }
    }
}

#[allow(clippy::upper_case_acronyms)]
enum SwiftSDK {
    MacOS,
    IOS,
    IOSSimulator,
}

impl SwiftSDK {
    fn from_os(os: &RustTargetOS) -> Self {
        let target = env::var("TARGET").unwrap();
        let simulator = target.ends_with("ios-sim")
            || (target.starts_with("x86_64") && target.ends_with("ios"));

        match os {
            RustTargetOS::MacOS => Self::MacOS,
            RustTargetOS::IOS if simulator => Self::IOSSimulator,
            RustTargetOS::IOS => Self::IOS,
        }
    }

    fn clang_lib_extension(&self) -> &'static str {
        match self {
            Self::MacOS => "osx",
            Self::IOS => "ios",
            Self::IOSSimulator => "iossim",
        }
    }
}

impl Display for SwiftSDK {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::MacOS => write!(f, "macosx"),
            Self::IOSSimulator => write!(f, "iphonesimulator"),
            Self::IOS => write!(f, "iphoneos"),
        }
    }
}

struct RustTarget {
    arch: String,
    os: RustTargetOS,
    sdk: SwiftSDK,
}

impl RustTarget {
    fn from_env() -> Self {
        let arch = env::var("CARGO_CFG_TARGET_ARCH").unwrap();
        let os = RustTargetOS::from_env();
        let sdk = SwiftSDK::from_os(&os);

        Self { arch, os, sdk }
    }

    fn swift_target_triple(
        &self,
        minimum_macos_version: &str,
        minimum_ios_version: Option<&str>,
    ) -> String {
        let unversioned = self.unversioned_swift_target_triple();
        format!(
            "{unversioned}{}{}",
            match (&self.os, minimum_ios_version) {
                (RustTargetOS::MacOS, _) => minimum_macos_version,
                (RustTargetOS::IOS, Some(version)) => version,
                _ => "",
            },
            // simulator suffix
            matches!(self.sdk, SwiftSDK::IOSSimulator)
                .then(|| "-simulator".to_string())
                .unwrap_or_default()
        )
    }

    fn unversioned_swift_target_triple(&self) -> String {
        format!(
            "{}-apple-{}",
            match self.arch.as_str() {
                "aarch64" => "arm64",
                a => a,
            },
            self.os.to_swift(),
        )
    }
}

struct SwiftPackage {
    name: String,
    path: PathBuf,
}

/// Builder for linking the Swift runtime and custom packages.
#[cfg(feature = "build")]
pub struct SwiftLinker {
    packages: Vec<SwiftPackage>,
    macos_min_version: String,
    ios_min_version: Option<String>,
}

impl SwiftLinker {
    /// Creates a new [`SwiftLinker`] with a minimum macOS verison.
    ///
    /// Minimum macOS version must be at least 10.13.
    pub fn new(macos_min_version: &str) -> Self {
        Self {
            packages: vec![],
            macos_min_version: macos_min_version.to_string(),
            ios_min_version: None,
        }
    }

    /// Instructs the [`SwiftLinker`] to also compile for iOS
    /// using the specified minimum iOS version.
    ///
    /// Minimum iOS version must be at least 11.
    pub fn with_ios(mut self, min_version: &str) -> Self {
        self.ios_min_version = Some(min_version.to_string());
        self
    }

    /// Adds a package to be linked against.
    /// `name` should match the `name` field in your `Package.swift`,
    /// and `path` should point to the root of your Swift package relative
    /// to your crate's root.
    pub fn with_package(mut self, name: &str, path: impl AsRef<Path>) -> Self {
        self.packages.extend([SwiftPackage {
            name: name.to_string(),
            path: path.as_ref().into(),
        }]);

        self
    }

    /// Links the Swift runtime, then builds and links the provided packages.
    /// This does not (yet) automatically rebuild your Swift files when they are modified,
    /// you'll need to modify/save your `build.rs` file for that.

    pub fn link(self) {
        let swift_env = SwiftEnv::new(&self.macos_min_version, self.ios_min_version.as_deref());

        #[allow(clippy::uninlined_format_args)]
        for path in swift_env.paths.runtime_library_paths {
            println!("cargo:rustc-link-search=native={path}");
        }

        let debug = env::var("DEBUG").unwrap() == "true";
        let configuration = if debug { "debug" } else { "release" };
        let rust_target = RustTarget::from_env();

        link_clang_rt(&rust_target);

        for package in self.packages {
            let package_path =
                Path::new(&env::var("CARGO_MANIFEST_DIR").unwrap()).join(&package.path);
            let out_path = Path::new(&env::var("OUT_DIR").unwrap())
                .join("swift-rs")
                .join(&package.name);

            let sdk_path_output = Command::new("xcrun")
                .args(["--sdk", &rust_target.sdk.to_string(), "--show-sdk-path"])
                .output()
                .unwrap();
            if !sdk_path_output.status.success() {
                panic!(
                    "Failed to get SDK path with `xcrun --sdk {} --show-sdk-path`",
                    rust_target.sdk
                );
            }

            let sdk_path = String::from_utf8_lossy(&sdk_path_output.stdout);

            let mut command = Command::new("swift");
            command.current_dir(&package.path);

            let arch = match std::env::consts::ARCH {
                "aarch64" => "arm64",
                arch => arch,
            };

            let mut swift_target_triple = rust_target
                .swift_target_triple(&self.macos_min_version, self.ios_min_version.as_deref());

            // Xcode 27's SwiftPM appends the host -sdk/-target after the -Xswiftc
            // overrides, so `--arch` + `-Xswiftc -target ios-sim` compiles against
            // the macOS SDK (AppKit / CSIdentityBase.h failure). Pass --triple
            // instead. macOS host builds keep the legacy path.
            // See https://github.com/Brendonovich/swift-rs (unreleased master).
            let xcode27 = xcode_major_version().map(|v| v >= 27).unwrap_or(false);
            let cross_compiling = !matches!(rust_target.os, RustTargetOS::MacOS);
            let use_triple = cross_compiling && xcode27;

            // Xcode 27 SDKs reject iOS deployment targets below 15.
            if xcode27 {
                clamp_ios_deployment_target(&mut swift_target_triple, 15);
            }

            command
                .arg("build")
                .args(["--sdk", sdk_path.trim()])
                .args(["-c", configuration]);

            if use_triple {
                command.args(["--triple", &swift_target_triple]);
            } else {
                command.args(["--arch", arch]);
            }

            command.args(["--build-path", &out_path.display().to_string()]);

            if !use_triple {
                command
                    .args(["-Xswiftc", "-sdk"])
                    .args(["-Xswiftc", sdk_path.trim()])
                    .args(["-Xswiftc", "-target"])
                    .args(["-Xswiftc", &swift_target_triple]);
            }

            command
                .args(["-Xcc", &format!("--target={swift_target_triple}")])
                .args(["-Xcxx", &format!("--target={swift_target_triple}")]);

            if !command.status().unwrap().success() {
                panic!("Failed to compile swift package {}", package.name);
            }

            let search_path = if xcode27 {
                let lib_file = format!("lib{}.a", package.name);
                let direct = out_path.join(configuration);
                if direct.join(&lib_file).exists() {
                    direct
                } else {
                    xcode27_products_dir(&out_path, configuration, &lib_file).unwrap_or(direct)
                }
            } else {
                out_path
                    .join(format!("{}-apple-macosx", arch))
                    .join(configuration)
            };

            if xcode27 {
                globalize_cdecl_symbols(
                    &search_path.join(format!("lib{}.a", package.name)),
                    &package.name,
                );
            }

            println!("cargo:rerun-if-changed={}", package_path.display());
            println!("cargo:rustc-link-search=native={}", search_path.display());
            println!("cargo:rustc-link-lib=static={}", package.name);
        }
    }
}

fn link_clang_rt(rust_target: &RustTarget) {
    println!(
        "cargo:rustc-link-lib=clang_rt.{}",
        rust_target.sdk.clang_lib_extension()
    );
    println!("cargo:rustc-link-search={}", clang_link_search_path());
}

fn clang_link_search_path() -> String {
    let output = std::process::Command::new(
        std::env::var("SWIFT_RS_CLANG").unwrap_or_else(|_| "/usr/bin/clang".to_string()),
    )
    .arg("--print-search-dirs")
    .output()
    .unwrap();
    if !output.status.success() {
        panic!("Can't get search paths from clang");
    }
    let stdout = String::from_utf8_lossy(&output.stdout);
    for line in stdout.lines() {
        if line.contains("libraries: =") {
            let path = line.split('=').nth(1).unwrap();
            return format!("{}/lib/darwin", path);
        }
    }
    panic!("clang is missing search paths");
}

fn xcode_major_version() -> Option<u32> {
    let output = Command::new("xcrun")
        .args(["xcodebuild", "-version"])
        .output()
        .ok()?;
    if !output.status.success() {
        return None;
    }
    let stdout = String::from_utf8_lossy(&output.stdout);
    let first_line = stdout.lines().next()?;
    let version = first_line.strip_prefix("Xcode ")?.trim();
    version.split('.').next()?.parse().ok()
}

fn clamp_ios_deployment_target(triple: &mut String, min_major: u32) {
    let Some(idx) = triple.find("apple-ios") else {
        return;
    };
    let head_end = idx + "apple-ios".len();
    let rest = &triple[head_end..];
    let (ver, suffix) = match rest.find('-') {
        Some(i) => (&rest[..i], &rest[i..]),
        None => (rest, ""),
    };
    let major = ver.split('.').next().and_then(|m| m.parse::<u32>().ok());
    if matches!(major, Some(m) if m > 0 && m < min_major) {
        *triple = format!("{}{}.0{}", &triple[..head_end], min_major, suffix);
    }
}

fn xcode27_products_dir(
    out_path: &Path,
    configuration: &str,
    lib_file: &str,
) -> Option<PathBuf> {
    for base in [
        out_path.join("Products"),
        out_path.join("out").join("Products"),
    ] {
        let Ok(entries) = std::fs::read_dir(&base) else {
            continue;
        };
        for entry in entries.flatten() {
            let name = entry.file_name().to_string_lossy().to_lowercase();
            if name.starts_with(&configuration.to_lowercase())
                && entry.path().join(lib_file).exists()
            {
                return Some(entry.path());
            }
        }
    }
    None
}

fn globalize_cdecl_symbols(archive: &Path, package_name: &str) {
    if !archive.exists() {
        return;
    }
    let Ok(nm) = Command::new("nm").arg(archive).output() else {
        return;
    };
    let norm = |s: &str| {
        s.to_lowercase()
            .replace('-', "_")
            .replace(' ', "_")
    };
    let pkg = norm(package_name);
    let stdout = String::from_utf8_lossy(&nm.stdout);
    let mut in_own_member = false;
    let mut occurrences: HashMap<String, u32> = HashMap::new();
    let mut candidates: Vec<String> = Vec::new();
    for line in stdout.lines() {
        if line.ends_with(':') {
            let header = line.trim_end_matches(':').trim_end_matches(')');
            let member = header.rsplit('(').next().unwrap_or(header);
            if let Some(module) = member.strip_suffix(".o") {
                in_own_member = norm(module) == pkg;
                continue;
            }
        }
        let mut it = line.split_whitespace();
        let (Some(_addr), Some(kind), Some(name), None) =
            (it.next(), it.next(), it.next(), it.next())
        else {
            continue;
        };
        *occurrences.entry(name.to_string()).or_insert(0) += 1;
        if !in_own_member || kind != "t" || !name.starts_with('_') {
            continue;
        }
        let bare = &name[1..];
        let c_named = !bare.is_empty()
            && !bare.starts_with('_')
            && bare.chars().all(|c| c.is_ascii_alphanumeric() || c == '_')
            && !bare.contains("block_copy_helper")
            && !bare.contains("block_destroy_helper");
        if c_named && !candidates.iter().any(|s| s == name) {
            candidates.push(name.to_string());
        }
    }
    let syms: Vec<String> = candidates
        .into_iter()
        .filter(|s| occurrences.get(s).copied().unwrap_or(0) <= 1)
        .collect();
    if syms.is_empty() {
        return;
    }
    let Some(objcopy) = rustup_llvm_objcopy() else {
        println!(
            "cargo:warning=swift-rs: llvm-objcopy not found (run `rustup component add \
 llvm-tools`); @_cdecl symbols stay internalized on Xcode 27"
        );
        return;
    };
    let mut cmd = Command::new(objcopy);
    for s in &syms {
        cmd.arg(format!("--globalize-symbol={s}"));
    }
    cmd.arg(archive);
    let _ = cmd.status();
}

fn rustup_llvm_objcopy() -> Option<PathBuf> {
    let sysroot = Command::new("rustc")
        .args(["--print", "sysroot"])
        .output()
        .ok()?;
    let sysroot = String::from_utf8_lossy(&sysroot.stdout).trim().to_string();
    let host = format!("{}-apple-darwin", std::env::consts::ARCH);
    let p = Path::new(&sysroot)
        .join("lib/rustlib")
        .join(&host)
        .join("bin/llvm-objcopy");
    p.exists().then_some(p)
}
