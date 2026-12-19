package dev.cobackup.data

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.withContext
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.sse.EventSource
import okhttp3.sse.EventSourceListener
import okhttp3.sse.EventSources
import java.io.IOException
import java.util.concurrent.TimeUnit

class DaemonClient(
    private val baseUrl: String = "http://127.0.0.1:41900",
) {
    @Volatile
    private var token: String = ""

    private val json = Json {
        ignoreUnknownKeys = true
        encodeDefaults = true
        isLenient = true
    }

    private val mediaType = "application/json; charset=utf-8".toMediaType()

    private val httpClient = OkHttpClient.Builder()
        .connectTimeout(5, TimeUnit.SECONDS)
        .readTimeout(60, TimeUnit.SECONDS)
        .writeTimeout(30, TimeUnit.SECONDS)
        .build()

    private val sseClient = OkHttpClient.Builder()
        .connectTimeout(5, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .retryOnConnectionFailure(true)
        .build()

    fun setToken(newToken: String) {
        token = newToken.trim()
    }

    fun hasToken(): Boolean = token.isNotBlank()

    private fun requestBuilder(path: String): Request.Builder =
        Request.Builder()
            .url(baseUrl + path)
            .header("Authorization", "Bearer $token")

    private suspend inline fun <reified T> get(path: String): Result<T> = withContext(Dispatchers.IO) {
        runCatching {
            val req = requestBuilder(path).get().build()
            httpClient.newCall(req).execute().use { resp ->
                val body = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) {
                    throw IOException(extractError(resp.code, body))
                }
                json.decodeFromString<T>(body)
            }
        }
    }

    private suspend inline fun <reified Req, reified Resp> sendJson(
        method: String,
        path: String,
        payload: Req?,
    ): Result<Resp> = withContext(Dispatchers.IO) {
        runCatching {
            val rawBody = if (payload != null) {
                json.encodeToString(payload).toRequestBody(mediaType)
            } else {
                "{}".toRequestBody(mediaType)
            }
            val req = requestBuilder(path).method(method, rawBody).build()
            httpClient.newCall(req).execute().use { resp ->
                val body = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) {
                    throw IOException(extractError(resp.code, body))
                }
                json.decodeFromString<Resp>(body)
            }
        }
    }

    private suspend fun sendNoContent(method: String, path: String): Result<Unit> = withContext(Dispatchers.IO) {
        runCatching {
            val builder = requestBuilder(path)
            val req = when (method) {
                "DELETE" -> builder.delete().build()
                "POST" -> builder.post("{}".toRequestBody(mediaType)).build()
                else -> builder.method(method, null).build()
            }
            httpClient.newCall(req).execute().use { resp ->
                val body = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) {
                    throw IOException(extractError(resp.code, body))
                }
            }
        }
    }

    private fun extractError(code: Int, body: String): String {
        val parsed = runCatching { json.decodeFromString<ErrorResponse>(body).error }.getOrNull()
        return if (!parsed.isNullOrBlank()) parsed else "HTTP $code: ${body.take(160)}"
    }

    // --- API Endpoints ---

    suspend fun health(): Result<HealthResponse> = get("/api/v1/health")

    suspend fun getConfig(): Result<DaemonConfig> = get("/api/v1/config")

    suspend fun saveConfig(cfg: DaemonConfig): Result<DaemonConfig> =
        sendJson("PUT", "/api/v1/config", cfg)

    suspend fun listRepos(): Result<List<Repo>> = get("/api/v1/repos")

    suspend fun createRepo(req: RepoUpsertRequest): Result<Repo> =
        sendJson("POST", "/api/v1/repos", req)

    suspend fun updateRepo(id: String, req: RepoUpsertRequest): Result<Repo> =
        sendJson("PUT", "/api/v1/repos/$id", req)

    suspend fun deleteRepo(id: String): Result<Unit> =
        sendNoContent("DELETE", "/api/v1/repos/$id")

    suspend fun testRepo(id: String): Result<RepoTestResult> =
        sendJson<Unit, RepoTestResult>("POST", "/api/v1/repos/$id/test", null)

    suspend fun initRepo(id: String): Result<Unit> =
        sendNoContent("POST", "/api/v1/repos/$id/init")

    suspend fun repoStats(id: String): Result<RepoStats> =
        get("/api/v1/repos/$id/stats")

    suspend fun pruneRepo(id: String): Result<Unit> =
        sendNoContent("POST", "/api/v1/repos/$id/prune")

    suspend fun listSnapshots(repoId: String, pkg: String? = null): Result<List<SnapshotInfo>> {
        val q = if (!pkg.isNullOrBlank()) "?pkg=$pkg" else ""
        return get("/api/v1/repos/$repoId/snapshots$q")
    }

    suspend fun deleteSnapshot(repoId: String, snapId: String, prune: Boolean = false): Result<Unit> =
        sendNoContent("DELETE", "/api/v1/repos/$repoId/snapshots/$snapId?prune=$prune")

    suspend fun deleteSnapshotsBatch(
        repoId: String,
        snapIds: List<String>,
        prune: Boolean = false,
    ): Result<SnapshotBatchDeleteResponse> =
        sendJson(
            "POST",
            "/api/v1/repos/$repoId/snapshots/delete-batch",
            SnapshotBatchDeleteRequest(snapshotIds = snapIds, prune = prune),
        )

    suspend fun listModules(): Result<List<KsuModuleInfo>> = get("/api/v1/modules")

    suspend fun browseStorage(path: String): Result<StorageBrowseResponse> {
        val encoded = java.net.URLEncoder.encode(path, "UTF-8")
        return get("/api/v1/storage/browse?path=$encoded")
    }

    suspend fun listFileTargets(): Result<List<FileBackupTarget>> = get("/api/v1/file-targets")

    suspend fun saveFileTarget(target: FileBackupTarget): Result<FileBackupTarget> =
        sendJson("POST", "/api/v1/file-targets", target)

    suspend fun deleteFileTarget(id: String): Result<Unit> =
        sendNoContent("DELETE", "/api/v1/file-targets/$id")

    suspend fun startBackup(req: BackupRequest): Result<OpIdResponse> =
        sendJson("POST", "/api/v1/jobs/backup", req)

    suspend fun startRestore(req: RestoreRequest): Result<OpIdResponse> =
        sendJson("POST", "/api/v1/jobs/restore", req)

    suspend fun startModuleBackup(req: ModuleBackupRequest): Result<OpIdResponse> =
        sendJson("POST", "/api/v1/jobs/backup-modules", req)

    suspend fun startModuleRestore(req: ModuleRestoreRequest): Result<OpIdResponse> =
        sendJson("POST", "/api/v1/jobs/restore-modules", req)

    suspend fun startAdbEnvBackup(req: AdbEnvBackupRequest): Result<OpIdResponse> =
        sendJson("POST", "/api/v1/jobs/backup-adb", req)

    suspend fun startAdbEnvRestore(req: AdbEnvRestoreRequest): Result<OpIdResponse> =
        sendJson("POST", "/api/v1/jobs/restore-adb", req)

    suspend fun startFileBackup(req: FileBackupRequest): Result<OpIdResponse> =
        sendJson("POST", "/api/v1/jobs/backup-files", req)

    suspend fun startFileRestore(req: FileRestoreRequest): Result<OpIdResponse> =
        sendJson("POST", "/api/v1/jobs/restore-files", req)

    suspend fun startBatchRestore(req: BatchRestoreRequest): Result<OpIdResponse> =
        sendJson("POST", "/api/v1/jobs/restore-batch", req)

    suspend fun currentJob(): Result<CurrentJobEnvelope> = get("/api/v1/jobs/current")

    suspend fun cancelJob(opId: String): Result<Unit> =
        sendNoContent("POST", "/api/v1/jobs/$opId/cancel")

    suspend fun listSchedules(): Result<List<Schedule>> = get("/api/v1/schedules")

    suspend fun createSchedule(sc: Schedule): Result<Schedule> =
        sendJson("POST", "/api/v1/schedules", sc)

    suspend fun updateSchedule(id: String, sc: Schedule): Result<Schedule> =
        sendJson("PUT", "/api/v1/schedules/$id", sc)

    suspend fun deleteSchedule(id: String): Result<Unit> =
        sendNoContent("DELETE", "/api/v1/schedules/$id")

    suspend fun runScheduleNow(id: String): Result<OpIdResponse> =
        sendJson<Unit, OpIdResponse>("POST", "/api/v1/schedules/$id/run?force=true", null)

    suspend fun listLogs(limit: Int = 50): Result<List<AuditRecord>> =
        get("/api/v1/logs?limit=$limit")

    // --- SSE Event Stream ---

    fun observeEvents(): Flow<SSEEvent> = callbackFlow {
        val factory = EventSources.createFactory(sseClient)
        var currentSource: EventSource? = null
        var closed = false

        fun connect() {
            if (closed || token.isBlank()) return
            val req = requestBuilder("/api/v1/events")
                .header("Accept", "text/event-stream")
                .get()
                .build()
            currentSource = factory.newEventSource(
                req,
                object : EventSourceListener() {
                    override fun onEvent(
                        eventSource: EventSource,
                        id: String?,
                        type: String?,
                        data: String,
                    ) {
                        runCatching { json.decodeFromString<SSEEvent>(data) }
                            .onSuccess { trySend(it) }
                    }

                    override fun onFailure(eventSource: EventSource, t: Throwable?, response: Response?) {
                        if (!closed) {
                            // Reconnect handled by coroutine loop below
                            trySend(SSEEvent(type = "sse_disconnected"))
                        }
                    }

                    override fun onClosed(eventSource: EventSource) {
                        if (!closed) {
                            trySend(SSEEvent(type = "sse_disconnected"))
                        }
                    }
                },
            )
        }

        connect()

        awaitClose {
            closed = true
            currentSource?.cancel()
        }
    }
}
