//! Put in core/src/bin/ of a disposable LovelyCopy checkout and build with
//! cargo build --locked --release -p lovelycopy-core --bin lovely_bench
//! Only intended for generated benchmark fixtures and empty destinations.
use lovelycopy_core::{run_job, unbounded, Controller, CopyOptions, Job, Operation};
use std::{env, path::PathBuf, process::ExitCode, thread};

fn main() -> ExitCode {
    let mut args = env::args_os().skip(1);
    let mut options = CopyOptions::default();
    options.operation = match args.next().as_deref().and_then(|s| s.to_str()) {
        Some("copy") => Operation::Copy,
        Some("move") => Operation::Move,
        _ => return ExitCode::from(2),
    };
    let (Some(src), Some(dest), None) = (args.next(), args.next(), args.next()) else {
        return ExitCode::from(2);
    };
    let dest = PathBuf::from(dest);
    if !dest.read_dir().is_ok_and(|mut entries| entries.next().is_none()) {
        eprintln!("Expected an empty destination directory");
        return ExitCode::from(2);
    }
    let job = Job::new(vec![src.into()], dest, options);
    let (tx, rx) = unbounded();
    let drain = thread::spawn(move || while rx.recv().is_ok() {});
    let summary = run_job(job, Controller::new(), tx);
    drain.join().unwrap();
    if summary.files_failed > 0 || !summary.errors.is_empty() {
        eprintln!("{summary:?}");
        return ExitCode::FAILURE;
    }
    ExitCode::SUCCESS
}
