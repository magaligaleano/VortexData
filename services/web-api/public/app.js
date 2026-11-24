const authSection = document.querySelector("#authSection");
const appSection = document.querySelector("#appSection");
const authForm = document.querySelector("#authForm");
const authSubmit = document.querySelector("#authSubmit");
const loginTab = document.querySelector("#loginTab");
const registerTab = document.querySelector("#registerTab");
const notice = document.querySelector("#notice");

let authMode = "login";
let pollingJobId = null;
let pollTimer = null;

function token() {
  return localStorage.getItem("vortexdata_token");
}

function showNotice(message) {
  notice.textContent = message;
  notice.classList.remove("hidden");
  setTimeout(() => notice.classList.add("hidden"), 5000);
}

function setAuthenticated(email, userToken) {
  localStorage.setItem("vortexdata_token", userToken);
  localStorage.setItem("vortexdata_email", email);
  authSection.classList.add("hidden");
  appSection.classList.remove("hidden");
  document.querySelector("#accountEmail").textContent = email;
  refreshJobs();
}

function setLoggedOut() {
  localStorage.removeItem("vortexdata_token");
  localStorage.removeItem("vortexdata_email");
  appSection.classList.add("hidden");
  authSection.classList.remove("hidden");
  if (pollTimer) clearInterval(pollTimer);
}

function setAuthMode(mode) {
  authMode = mode;
  loginTab.classList.toggle("active", mode === "login");
  registerTab.classList.toggle("active", mode === "register");
  authSubmit.textContent = mode === "login" ? "Iniciar sesión" : "Crear cuenta";
  document.querySelector("#password").autocomplete = mode === "login" ? "current-password" : "new-password";
}

loginTab.addEventListener("click", () => setAuthMode("login"));
registerTab.addEventListener("click", () => setAuthMode("register"));

authForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  authSubmit.disabled = true;
  try {
    const email = document.querySelector("#email").value.trim();
    const password = document.querySelector("#password").value;
    const response = await fetch(`/auth/${authMode}`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ email, password }),
    });
    const body = await response.json();
    if (!response.ok) throw new Error(body.error || "No se pudo autenticar");
    setAuthenticated(body.user.email, body.token);
  } catch (error) {
    showNotice(error.message);
  } finally {
    authSubmit.disabled = false;
  }
});

document.querySelector("#logoutButton").addEventListener("click", setLoggedOut);

document.querySelector("#uploadForm").addEventListener("submit", async (event) => {
  event.preventDefault();
  const input = document.querySelector("#csvFile");
  if (!input.files[0]) return;
  const submit = event.submitter;
  submit.disabled = true;
  try {
    const form = new FormData();
    form.append("file", input.files[0]);
    const response = await fetch("/jobs", {
      method: "POST",
      headers: { authorization: `Bearer ${token()}` },
      body: form,
    });
    const body = await response.json();
    if (!response.ok) throw new Error(body.error || "No se pudo crear el job");
    pollingJobId = body.id;
    input.value = "";
    await refreshJobs();
  } catch (error) {
    showNotice(error.message);
  } finally {
    submit.disabled = false;
  }
});

async function refreshJobs() {
  if (!token()) return;
  try {
    const jobsResponse = await fetch("/jobs", {
      headers: { authorization: `Bearer ${token()}` },
    });
    const jobs = await jobsResponse.json();
    if (!jobsResponse.ok) throw new Error(jobs.error || "No se pudieron consultar los jobs");
    renderJobs(jobs);
    startPolling(jobs);
  } catch (error) {
    showNotice(error.message);
  }
}

async function refreshJobsForPolling() {
  if (!pollingJobId) return;
  try {
    const response = await fetch(`/jobs/${pollingJobId}`, {
      headers: { authorization: `Bearer ${token()}` },
    });
    const job = await response.json();
    if (!response.ok) throw new Error(job.error || "No se pudo consultar el job");
    renderJobs([job]);
    if (job.status === "COMPLETED" || job.status === "FAILED") {
      pollingJobId = null;
      if (pollTimer) {
        clearInterval(pollTimer);
        pollTimer = null;
      }
    }
  } catch (error) {
    showNotice(error.message);
  }
}

function startPolling(jobs) {
  const pendingJob = jobs.find((job) => job.status === "PENDING" || job.status === "PROCESSING");
  pollingJobId = pendingJob?.id ?? null;
  if (pollTimer) clearInterval(pollTimer);
  if (pollingJobId) pollTimer = setInterval(refreshJobsForPolling, 1500);
}

function renderJobs(jobs) {
  const list = document.querySelector("#jobList");
  list.innerHTML = jobs.map((job) => `
    <article class="job">
      <div>
        <strong>${escapeHtml(job.originalName)}</strong>
        <small>${job.totalRows ?? 0} totales · ${job.validRows ?? 0} válidas · ${job.invalidRows ?? 0} inválidas · intento ${job.attemptCount ?? 0}</small>
        ${job.errorMessage ? `<small><br>${escapeHtml(job.errorMessage)}</small>` : ""}
      </div>
      <span class="status status-${job.status}">${job.status}</span>
    </article>
  `).join("");
}

function escapeHtml(value) {
  const element = document.createElement("span");
  element.textContent = String(value ?? "");
  return element.innerHTML;
}

document.querySelector("#refreshJobs").addEventListener("click", refreshJobsForPolling);

if (token()) {
  setAuthenticated(localStorage.getItem("vortexdata_email") || "Usuario", token());
}
