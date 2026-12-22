use super::{parser::parse_account_chat_logs, AccountChatLogs, ChatRecord};
use rusqlite::{params, Connection, OptionalExtension};
use serde::Serialize;
use std::collections::{BTreeMap, HashMap};
use std::path::Path;
use tauri::{AppHandle, Manager};

#[derive(Serialize)]
pub struct History {
    accounts: Vec<AccountChatLogs>,
    archived_keys: Vec<String>,
    total: usize,
}

fn open(root: &Path, owner_id: u64) -> Result<Connection, String> {
    if owner_id == 0 {
        return Err("Missing RPBox account".into());
    }
    let dir = root.join("story-history");
    std::fs::create_dir_all(&dir).map_err(|e| e.to_string())?;
    let db =
        Connection::open(dir.join(format!("{owner_id}.sqlite3"))).map_err(|e| e.to_string())?;
    db.busy_timeout(std::time::Duration::from_secs(10))
        .map_err(|e| e.to_string())?;
    db.execute_batch(
        "
        PRAGMA foreign_keys=ON;
        CREATE TABLE IF NOT EXISTS sources (
            file TEXT PRIMARY KEY, stamp TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS profiles (
            id INTEGER PRIMARY KEY, payload TEXT NOT NULL UNIQUE
        );
        CREATE TABLE IF NOT EXISTS records (
            key TEXT PRIMARY KEY, timestamp INTEGER NOT NULL,
            payload TEXT NOT NULL, profile_id INTEGER REFERENCES profiles(id),
            archived INTEGER NOT NULL DEFAULT 0
        );
        CREATE INDEX IF NOT EXISTS records_time ON records(timestamp DESC, key DESC);
    ",
    )
    .map_err(|e| e.to_string())?;
    Ok(db)
}

// Read only changed files in the background. Commit the records before updating
// the watermark, so a failed scan can always be retried.
fn import(db: &mut Connection, wow_path: &str, force: bool) -> Result<usize, String> {
    let root = crate::wow_path::normalize_wow_path(wow_path).ok_or("无效的魔兽世界目录")?;
    let mut count = 0;
    let mut failed = Vec::new();
    for entry in std::fs::read_dir(root.join("Account")).map_err(|e| e.to_string())? {
        let folder = entry.map_err(|e| e.to_string())?.path();
        let Some(account) = folder.file_name().and_then(|s| s.to_str()) else {
            continue;
        };
        if !folder.is_dir() || account == "SavedVariables" {
            continue;
        }
        let variables = folder.join("SavedVariables");
        let mut file = variables.join("RPBox_Addon.lua");
        if !file.is_file() {
            file = variables.join("RPBox_ChatLog.lua");
        }
        if !file.is_file() {
            continue;
        }
        let meta = file.metadata().map_err(|e| e.to_string())?;
        let stamp = format!(
            "{}-{:?}",
            meta.len(),
            meta.modified().map_err(|e| e.to_string())?
        );
        let key = file.to_string_lossy();
        let previous: Option<String> = db
            .query_row(
                "SELECT stamp FROM sources WHERE file=?",
                [key.as_ref()],
                |r| r.get(0),
            )
            .optional()
            .map_err(|e| e.to_string())?;
        if !force && previous.as_ref() == Some(&stamp) {
            continue;
        }
        match parse_account_chat_logs(&folder, account) {
            Ok(logs) => {
                count += merge(db, vec![logs])?;
                db.execute(
                    "INSERT OR REPLACE INTO sources(file,stamp) VALUES(?,?)",
                    params![key, stamp],
                )
                .map_err(|e| e.to_string())?;
            }
            Err(err) => failed.push(err),
        }
    }
    if !failed.is_empty() {
        return Err(failed.join(", "));
    }
    Ok(count)
}

// A missing account or truncated SavedVariables file is never a deletion.
fn merge(db: &mut Connection, logs: Vec<AccountChatLogs>) -> Result<usize, String> {
    let tx = db.transaction().map_err(|e| e.to_string())?;
    let mut added = 0;
    {
        let mut exists = tx
            .prepare("SELECT 1 FROM records WHERE key=?")
            .map_err(|e| e.to_string())?;
        let mut profile_ids = HashMap::new();
        let mut insert = tx
            .prepare("INSERT INTO records(key,timestamp,payload,profile_id) VALUES(?,?,?,?)")
            .map_err(|e| e.to_string())?;
        for mut r in logs.into_iter().flat_map(|l| l.records) {
            if r.event.is_some()
                || r.mark.as_deref() == Some("S")
                || exists.exists([&r.record_key]).map_err(|e| e.to_string())?
            {
                continue;
            }
            // Keep each full profile only once. The timeline only needs the compact historical identity.
            let profile_id = match r.raw_profile.take() {
                Some(raw) => {
                    if let Some(id) = profile_ids.get(&raw) {
                        Some(*id)
                    } else {
                        tx.execute("INSERT OR IGNORE INTO profiles(payload) VALUES(?)", [&raw])
                            .map_err(|e| e.to_string())?;
                        let id: i64 = tx
                            .query_row("SELECT id FROM profiles WHERE payload=?", [&raw], |r| {
                                r.get(0)
                            })
                            .map_err(|e| e.to_string())?;
                        profile_ids.insert(raw, id);
                        Some(id)
                    }
                }
                None => None,
            };
            let data = serde_json::to_string(&r).map_err(|e| e.to_string())?;
            added += insert
                .execute(params![r.record_key, r.timestamp, data, profile_id])
                .map_err(|e| e.to_string())?;
        }
    }
    tx.commit().map_err(|e| e.to_string())?;
    Ok(added)
}

fn history(db: &Connection, limit: usize) -> Result<History, String> {
    let total = db
        .query_row("SELECT count(*) FROM records", [], |row| row.get(0))
        .map_err(|e| e.to_string())?;
    let mut query = db
        .prepare("SELECT payload, archived FROM records ORDER BY timestamp DESC, key DESC LIMIT ?")
        .map_err(|e| e.to_string())?;
    let mut rows = query.query([limit]).map_err(|e| e.to_string())?;
    let mut accounts = BTreeMap::new();
    let mut archived_keys = Vec::new();
    while let Some(row) = rows.next().map_err(|e| e.to_string())? {
        let payload: String = row.get(0).map_err(|e| e.to_string())?;
        let r: ChatRecord = serde_json::from_str(&payload).map_err(|e| e.to_string())?;
        if row.get::<_, bool>(1).map_err(|e| e.to_string())? {
            archived_keys.push(r.record_key.clone());
        }
        let account = accounts
            .entry(r.account_id.clone())
            .or_insert_with(|| AccountChatLogs {
                account_id: r.account_id.clone(),
                last_update: Some(r.timestamp),
                record_count: 0,
                records: Vec::new(),
            });
        account.record_count += 1;
        account.records.push(r);
    }
    Ok(History {
        accounts: accounts.into_values().collect(),
        archived_keys,
        total,
    })
}

fn mark(db: &mut Connection, keys: Vec<String>) -> rusqlite::Result<()> {
    let tx = db.transaction()?;
    {
        let mut q = tx.prepare("UPDATE records SET archived=1 WHERE key=?")?;
        for key in keys {
            q.execute([key])?;
        }
    }
    tx.commit()
}

fn profiles(db: &Connection, keys: Vec<String>) -> rusqlite::Result<HashMap<String, String>> {
    let mut result = HashMap::new();
    let mut q = db.prepare(
        "SELECT p.payload FROM records r JOIN profiles p ON r.profile_id=p.id WHERE r.key=?",
    )?;
    for key in keys {
        let mut rows = q.query([&key])?;
        if let Some(row) = rows.next()? {
            result.insert(key, row.get(0)?);
        }
    }
    Ok(result)
}

async fn with_db<T: Send + 'static>(
    app: AppHandle,
    owner_id: u64,
    action: impl FnOnce(&mut Connection) -> Result<T, String> + Send + 'static,
) -> Result<T, String> {
    let dir = app.path().app_data_dir().map_err(|e| e.to_string())?;
    tauri::async_runtime::spawn_blocking(move || action(&mut open(&dir, owner_id)?))
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
pub async fn import_chat_history(
    app: AppHandle,
    owner_id: u64,
    wow_path: String,
    force: bool,
) -> Result<usize, String> {
    with_db(app, owner_id, move |db| import(db, &wow_path, force)).await
}

#[tauri::command]
pub async fn load_chat_history(
    app: AppHandle,
    owner_id: u64,
    limit: usize,
) -> Result<History, String> {
    with_db(app, owner_id, move |db| history(db, limit)).await
}

#[tauri::command]
pub async fn mark_chat_archived(
    app: AppHandle,
    owner_id: u64,
    keys: Vec<String>,
) -> Result<(), String> {
    with_db(app, owner_id, move |db| {
        mark(db, keys).map_err(|e| e.to_string())
    })
    .await
}

#[tauri::command]
pub async fn chat_history_profiles(
    app: AppHandle,
    owner_id: u64,
    keys: Vec<String>,
) -> Result<HashMap<String, String>, String> {
    with_db(app, owner_id, move |db| {
        profiles(db, keys).map_err(|e| e.to_string())
    })
    .await
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn imports_lua_incrementally_and_survives_missing_plugin() {
        let dir = tempfile::tempdir().unwrap();
        let wtf = dir.path().join("WTF");
        let vars = wtf.join("Account/ACCOUNT-A/SavedVariables");
        std::fs::create_dir_all(&vars).unwrap();
        let source = vars.join("RPBox_Addon.lua");
        let wow = wtf.to_str().unwrap();
        let mut db = open(dir.path(), 1).unwrap();
        let line = r#"{ ["t"]=1753200000, ["c"]="SAY", ["s"]="A", ["m"]="first" }"#;
        for data in [
            line.to_string(),
            format!("{line}, {}", line.replace("first", "second")),
        ] {
            std::fs::write(
                &source,
                format!(r#"RPBox_ChatLog = {{ ["2026-07-22"] = {{ ["20"] = {{ {data} }} }} }}"#),
            )
            .unwrap();
            assert_eq!(import(&mut db, wow, false).unwrap(), 1);
            assert_eq!(import(&mut db, wow, false).unwrap(), 0);
            assert_eq!(import(&mut db, wow, true).unwrap(), 0);
        }
        std::fs::remove_file(&source).unwrap();
        drop(db);
        let mut db = open(dir.path(), 1).unwrap();
        assert_eq!(import(&mut db, wow, true).unwrap(), 0);
        assert_eq!(history(&db, 10).unwrap().total, 2);
    }

    fn sample() -> Vec<AccountChatLogs> {
        let records = ["a", "b"]
            .iter()
            .map(|key| {
                serde_json::from_value(serde_json::json!({
                    "record_key":key, "account_id":"wow", "timestamp":1700000000, "channel":"SAY",
                    "sender":{"gameID":"A"}, "content":"旅途", "identity_source":"snapshot",
                    "profile_snapshot":{"n":"历史名"}, "raw_profile":"original"
                }))
                .unwrap()
            })
            .collect();
        vec![AccountChatLogs {
            account_id: "wow".into(),
            last_update: None,
            record_count: 2,
            records,
        }]
    }
    #[test]
    fn survives_restart_source_loss_and_cloud_archive() {
        let dir = tempfile::tempdir().unwrap();
        let mut db = open(dir.path(), 1).unwrap();
        assert_eq!(merge(&mut db, sample()).unwrap(), 2);
        mark(&mut db, vec!["a".into()]).unwrap();
        drop(db);
        let mut db = open(dir.path(), 1).unwrap();
        assert_eq!(merge(&mut db, vec![]).unwrap(), 0);
        assert_eq!(merge(&mut db, sample()).unwrap(), 0);
        let saved = history(&db, 100).unwrap();
        assert_eq!(saved.total, 2);
        assert_eq!(saved.archived_keys, ["a"]);
        assert_eq!(saved.accounts[0].records[0].content, "旅途");
        assert_eq!(
            saved.accounts[0].records[0]
                .profile_snapshot
                .as_ref()
                .unwrap()
                .display_name
                .as_deref(),
            Some("历史名")
        );
        assert_eq!(profiles(&db, vec!["b".into()]).unwrap()["b"], "original");
        assert_eq!(
            db.query_row("SELECT COUNT(*) FROM profiles", [], |r| r.get::<_, i64>(0))
                .unwrap(),
            1
        );
        assert_eq!(history(&db, 1).unwrap().accounts[0].records.len(), 1);
        assert_eq!(
            history(&open(dir.path(), 2).unwrap(), 100).unwrap().total,
            0
        );
    }
}
