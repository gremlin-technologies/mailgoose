import { useCallback, useState } from "react";
import { Link, useParams } from "react-router";

import { useApi } from "../api/context";
import { attempt } from "../api/result";
import { Badge, LoadFailed, Loading, PageHeader, useLoad, type Loaded } from "../components";
import { useEmails } from "../pages/Emails";
import { useContactFields } from "../pages/Fields";
import { useForms } from "../pages/Forms";
import { useTags } from "../pages/Tags";
import { statusBadge, type Named } from "./automation";
import type { FlowItem } from "./flow";
import { Flowchart } from "./Flowchart";

/**
 * One automation's page: its name, status and the way back to the list,
 * then its draft as a flowchart (MG-145). Clicking a card selects it; the
 * selection lives here so the settings panel (MG-146) can open beside it.
 */
export function AutomationPage() {
  const api = useApi();
  const { id = "" } = useParams();
  const load = useCallback(
    () => attempt(() => api.GET("/v1/automations/{automation_id}", { params: { path: { automation_id: id } } })),
    [api, id],
  );
  const { state, reload } = useLoad(load);
  const tags = useTags();
  const forms = useForms();
  const fields = useContactFields();
  const emails = useEmails();
  const [selected, setSelected] = useState<FlowItem | null>(null);

  const crumb = (
    <p className="crumb">
      <Link to="/automations">Automations</Link>
    </p>
  );
  if (state.status === "loading") return <Loading />;
  if (state.status === "failed") {
    return (
      <section className="page">
        {crumb}
        <PageHeader title="Automation" />
        <LoadFailed failure={state.failure} retry={reload} />
      </section>
    );
  }
  const a = state.data;
  const badge = statusBadge[a.status];
  const lists = [tags, forms, fields, emails];
  const failed = lists.find((l) => l.state.status === "failed");
  const ready = lists.every((l) => l.state.status === "ok");
  return (
    <section className="page">
      {crumb}
      <PageHeader title={a.name}>
        <Badge tone={badge.tone}>{badge.label}</Badge>
      </PageHeader>
      {failed?.state.status === "failed" ? (
        <LoadFailed failure={failed.state.failure} retry={failed.reload} />
      ) : !ready ? (
        <Loading />
      ) : (
        <Flowchart
          definition={a.draft}
          refs={{ tags: named(tags.state), forms: named(forms.state), fields: named(fields.state), emails: named(emails.state) }}
          problems={a.problems}
          selected={selected}
          onSelect={setSelected}
        />
      )}
    </section>
  );
}

function named(state: Loaded<Named[]>): Named[] {
  return state.status === "ok" ? state.data : [];
}
