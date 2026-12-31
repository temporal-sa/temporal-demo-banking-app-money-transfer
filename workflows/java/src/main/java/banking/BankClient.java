package banking;

import banking.Transfers.BankRequest;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.IOException;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;
import java.util.Map;

/** Calls the bank's withdraw and deposit API. In this demo, the app's server plays the bank. */
public class BankClient {
    private static final ObjectMapper JSON = new ObjectMapper();

    /** The bank refused the call. A 5xx, 408 or 429 is worth retrying; other 4xx will fail again. */
    public static class BankException extends RuntimeException {
        private final int status;

        BankException(int status, String message) {
            super(message);
            this.status = status;
        }

        public boolean isRetryable() {
            return status >= 500 || status == 408 || status == 429;
        }
    }

    private final String baseUrl;
    // HTTP/1.1 because the default tries an HTTP/2 upgrade, and the API's server doesn't accept one.
    private final HttpClient http = HttpClient.newBuilder()
            .version(HttpClient.Version.HTTP_1_1)
            .connectTimeout(Duration.ofSeconds(5))
            .build();

    public BankClient(String baseUrl) {
        this.baseUrl = baseUrl == null ? "" : baseUrl.replaceAll("/$", "");
    }

    /** Takes the amount out of the request's account and returns the bank's confirmation ID. */
    public String withdraw(String transferId, BankRequest request, int attempt) {
        return call("withdraw", transferId, Map.of(
                "account", request.account(), "amount", request.amount(),
                "idempotency_key", request.idempotencyKey(), "attempt", attempt));
    }

    /** Puts the amount in the request's account and returns the bank's confirmation ID. */
    public String deposit(String transferId, BankRequest request, int attempt) {
        return call("deposit", transferId, Map.of(
                "account", request.account(), "amount", request.amount(),
                "idempotency_key", request.idempotencyKey(), "attempt", attempt));
    }

    /** Reverses the withdrawal with this confirmation ID and returns the bank's confirmation ID for the reversal. */
    public String undoWithdraw(String transferId, String withdrawalId, int attempt) {
        // The withdrawal's ID is the key: undoing the same withdrawal twice is one reversal.
        return call("undo-withdraw", transferId, Map.of(
                "withdrawal_id", withdrawalId, "idempotency_key", withdrawalId, "attempt", attempt));
    }

    private String call(String operation, String transferId, Map<String, Object> body) {
        if (baseUrl.isEmpty()) {
            throw new BankException(503, "BANKING_BACKEND_URL isn't set, so the bank can't be reached");
        }
        try {
            HttpRequest request = HttpRequest.newBuilder(URI.create(baseUrl + "/api/internal/bank/" + operation + "/" + transferId))
                    .timeout(Duration.ofSeconds(4))
                    .header("Content-Type", "application/json")
                    .POST(HttpRequest.BodyPublishers.ofString(JSON.writeValueAsString(body)))
                    .build();
            HttpResponse<String> response = http.send(request, HttpResponse.BodyHandlers.ofString());
            JsonNode reply = parse(response.body());
            if (response.statusCode() >= 400) {
                throw new BankException(response.statusCode(), reply.path("detail").asText("The bank refused the " + operation));
            }
            String confirmationId = reply.path("confirmation_id").asText("");
            if (confirmationId.isEmpty()) {
                throw new BankException(502, "The bank's reply had no confirmation ID");
            }
            return confirmationId;
        } catch (IOException e) {
            throw new BankException(503, "The bank can't be reached: " + e.getMessage());
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new BankException(503, "Interrupted while calling the bank");
        }
    }

    /** The reply's JSON, or an empty object if it isn't JSON, such as a proxy's error page. */
    private static JsonNode parse(String body) {
        try {
            JsonNode node = JSON.readTree(body);
            return node == null ? JSON.createObjectNode() : node;
        } catch (IOException e) {
            return JSON.createObjectNode();
        }
    }
}
