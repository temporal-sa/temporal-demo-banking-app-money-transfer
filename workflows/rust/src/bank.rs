//! The bank's withdraw and deposit API. In this demo, the app's server plays
//! the bank.

use std::time::Duration;

use serde::Deserialize;
use serde_json::{Value, json};

use crate::{backend::read_capped, types::BankRequest};

/// Bounds one call to the bank. The fake bank takes about a second. With a
/// callback to the API before and after it (up to the callback timeout each),
/// a hung bank still fails the Activity inside its 5 s StartToClose timeout, so
/// the Activity reports the failure itself.
pub const BANK_TIMEOUT: Duration = Duration::from_millis(2500);

/// The bank refusing a call. A 5xx, such as an outage, is worth retrying; a
/// 4xx, such as an invalid account, will fail again.
#[derive(Clone, Debug, PartialEq)]
pub struct BankError {
    pub status: u16,
    pub message: String,
}

impl BankError {
    /// Whether the same call may work later: an outage, a timeout or a rate
    /// limit.
    pub fn retryable(&self) -> bool {
        self.status >= 500 || self.status == 408 || self.status == 429
    }

    fn unavailable(message: impl Into<String>) -> Self {
        Self { status: 503, message: message.into() }
    }
}

impl std::fmt::Display for BankError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.message)
    }
}

impl std::error::Error for BankError {}

/// The reply's JSON, or nothing if it isn't JSON, such as a proxy's error page.
#[derive(Default, Deserialize)]
struct Reply {
    #[serde(default)]
    detail: String,
    #[serde(default)]
    confirmation_id: String,
}

/// Calls the bank. One client, and so one connection pool, for the process.
#[derive(Clone)]
pub struct BankClient {
    base_url: String,
    http: reqwest::Client,
}

impl BankClient {
    /// A client for the bank at `base_url`. With no URL, every call fails as
    /// an outage.
    pub fn new(base_url: &str) -> reqwest::Result<Self> {
        Ok(Self {
            base_url: base_url.trim_end_matches('/').to_string(),
            http: reqwest::Client::builder().timeout(BANK_TIMEOUT).build()?,
        })
    }

    /// Takes the amount out of the request's account and returns the bank's
    /// confirmation ID.
    pub async fn withdraw(&self, transfer_id: &str, request: &BankRequest, attempt: u32) -> Result<String, BankError> {
        self.call("withdraw", transfer_id, money(request, attempt)).await
    }

    /// Puts the amount in the request's account and returns the bank's
    /// confirmation ID.
    pub async fn deposit(&self, transfer_id: &str, request: &BankRequest, attempt: u32) -> Result<String, BankError> {
        self.call("deposit", transfer_id, money(request, attempt)).await
    }

    /// Reverses the withdrawal with this confirmation ID and returns the bank's
    /// confirmation ID for the reversal.
    pub async fn undo_withdraw(
        &self,
        transfer_id: &str,
        withdrawal_id: &str,
        attempt: u32,
    ) -> Result<String, BankError> {
        // The withdrawal's ID is the key: undoing the same withdrawal twice is one reversal.
        let body = json!({
            "withdrawal_id": withdrawal_id,
            "idempotency_key": withdrawal_id,
            "attempt": attempt,
        });
        self.call("undo-withdraw", transfer_id, body).await
    }

    async fn call(&self, operation: &str, transfer_id: &str, body: Value) -> Result<String, BankError> {
        if self.base_url.is_empty() {
            return Err(BankError::unavailable("BANKING_BACKEND_URL isn't set, so the bank can't be reached"));
        }
        let url = format!("{}/api/internal/bank/{operation}/{transfer_id}", self.base_url);
        let unreachable = |error: reqwest::Error| BankError::unavailable(format!("The bank can't be reached: {error}"));
        let response = self.http.post(url).json(&body).send().await.map_err(unreachable)?;
        let status = response.status().as_u16();
        // A reply cut short reads as no reply: an error status still fails
        // by its status, and a success fails for its missing confirmation ID.
        let data = read_capped(response).await.unwrap_or_default();
        let reply: Reply = serde_json::from_slice(&data).unwrap_or_default();

        if status >= 400 {
            let message =
                if reply.detail.is_empty() { format!("The bank refused the {operation}") } else { reply.detail };
            return Err(BankError { status, message });
        }
        if reply.confirmation_id.is_empty() {
            // Without the ID, a later undo couldn't name the withdrawal.
            return Err(BankError { status: 502, message: "The bank's reply had no confirmation ID".to_string() });
        }
        Ok(reply.confirmation_id)
    }
}

fn money(request: &BankRequest, attempt: u32) -> Value {
    json!({
        "account": request.account,
        "amount": request.amount,
        "idempotency_key": request.idempotency_key,
        "attempt": attempt,
    })
}
