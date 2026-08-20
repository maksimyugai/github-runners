export async function generateJitConfig(
  deps: {
    fetchImpl?: (url: string | URL, init?: RequestInit) => Promise<Response>;
  },
  token: string,
  owner: string,
  repo: string,
  labels: string[],
  runnerName: string,
  runnerGroupId: number,
  workFolder = "_work",
): Promise<string> {
  const fetchImpl = deps.fetchImpl ?? fetch;
  const response = await fetchImpl(
    `https://api.github.com/repos/${owner}/${repo}/actions/runners/generate-jitconfig`,
    {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/vnd.github+json",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        name: runnerName,
        runner_group_id: runnerGroupId,
        labels,
        work_folder: workFolder,
      }),
    },
  );
  if (!response.ok) {
    throw new Error(
      `generate-jitconfig failed for ${owner}/${repo}: HTTP ${response.status}`,
    );
  }
  const body = await response.json();
  return body.encoded_jit_config as string;
}
