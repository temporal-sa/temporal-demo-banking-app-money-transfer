package banking;

import banking.Transfers.BankConfirmation;
import banking.Transfers.BankRequest;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.sun.net.httpserver.HttpServer;
import io.temporal.failure.ActivityFailure;
import io.temporal.failure.ApplicationFailure;
import io.temporal.testing.TestActivityEnvironment;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;

/** Runs the withdraw and deposit Activities against a stand-in for the bank. */
class TransferActivitiesImplTest {
    private HttpServer bank;
    private final AtomicReference<String> lastRequest = new AtomicReference<>();
    private volatile int status = 200;
    private volatile String reply = "{\"status\":\"ok\",\"confirmation_id\":\"CONF-42\"}";
    private TestActivityEnvironment env;
    private TransferActivities activities;

    @BeforeEach
    void setUp() throws IOException {
        bank = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        bank.createContext("/api/internal/bank/", exchange -> {
            lastRequest.set(exchange.getRequestURI().getPath() + " "
                    + new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            byte[] body = reply.getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(status, body.length);
            exchange.getResponseBody().write(body);
            exchange.close();
        });
        bank.start();
        String url = "http://127.0.0.1:" + bank.getAddress().getPort();

        env = TestActivityEnvironment.newInstance();
        // No backend URL for step events: they're best effort and not under test.
        env.registerActivitiesImplementations(new TransferActivitiesImpl(new BackendClient(""), new BankClient(url)));
        activities = env.newActivityStub(TransferActivities.class);
    }

    @AfterEach
    void tearDown() {
        env.close();
        bank.stop(0);
    }

    private ApplicationFailure failureOf(Runnable call) {
        var e = assertThrows(ActivityFailure.class, call::run);
        return assertInstanceOf(ApplicationFailure.class, e.getCause());
    }

    @Test
    void aDepositReturnsTheBanksConfirmationId() {
        assertEquals("CONF-42", activities.deposit(new BankRequest("ACC-002", 10, "key-1")).confirmationId());
        assertTrue(lastRequest.get().startsWith("/api/internal/bank/deposit/"));
        // The test environment reports attempt 0, so the attempt number is checked
        // end to end instead: the app's server refuses an attempt below 1.
        assertTrue(lastRequest.get().contains("\"attempt\":"));
        assertTrue(lastRequest.get().contains("\"idempotency_key\":\"key-1\""));
    }

    @Test
    void anUndoSendsTheWithdrawalsConfirmationId() {
        reply = "{\"status\":\"ok\",\"confirmation_id\":\"CONF-U\"}";

        assertEquals("CONF-U", activities.undoWithdraw(new BankConfirmation("CONF-W")).confirmationId());
        assertTrue(lastRequest.get().startsWith("/api/internal/bank/undo-withdraw/"));
        assertTrue(lastRequest.get().contains("\"withdrawal_id\":\"CONF-W\""));
    }

    @Test
    void aBankOutageIsRetried() {
        status = 503;
        reply = "{\"detail\":\"Withdraw API unavailable\"}";

        var failure = failureOf(() -> activities.withdraw(new BankRequest("ACC-001", 10, "key-1")));

        assertFalse(failure.isNonRetryable());
        assertEquals("Withdraw API unavailable", failure.getOriginalMessage());
    }

    @Test
    void anInvalidAccountIsntRetried() {
        status = 422;
        reply = "{\"detail\":\"Account is invalid\"}";

        var failure = failureOf(() -> activities.deposit(new BankRequest("ACC-002", 10, "key-1")));

        assertTrue(failure.isNonRetryable());
        assertEquals("Account is invalid", failure.getOriginalMessage());
    }

    @ParameterizedTest
    @ValueSource(ints = {408, 429})
    void aTimeoutOrRateLimitIsRetried(int code) {
        status = code;
        reply = "{\"detail\":\"Try again later\"}";

        assertFalse(failureOf(() -> activities.withdraw(new BankRequest("ACC-001", 10, "key-1"))).isNonRetryable());
    }

    @Test
    void aReplyWithoutAConfirmationIdIsRetried() {
        reply = "{\"status\":\"ok\",\"confirmation_id\":\"\"}";

        var failure = failureOf(() -> activities.deposit(new BankRequest("ACC-002", 10, "key-1")));

        assertFalse(failure.isNonRetryable());
        assertEquals("The bank's reply had no confirmation ID", failure.getOriginalMessage());
    }

    @Test
    void aReplyThatIsntJsonStillFailsByItsStatus() {
        status = 502;
        reply = "<html>Bad Gateway</html>";

        assertFalse(failureOf(() -> activities.withdraw(new BankRequest("ACC-001", 10, "key-1"))).isNonRetryable());
    }
}
