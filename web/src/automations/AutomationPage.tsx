import { useCallback } from "react";
import { Link, useParams } from "react-router";

import { useApi } from "../api/context";
import { attempt } from "../api/result";
import { Badge, LoadFailed, Loading, PageHeader, useLoad } from "../components";
import { useForms } from "../pages/Forms";
import { useTags } from "../pages/Tags";
import { statusBadge, triggerText } from "./automation";

/**
 * One automation's page. Until the flowchart builder (MG-145) it shows the
 * automation's name, status and trigger, and the way back to the list.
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
  const trigger = triggerText(
    a.draft.trigger,
    tags.state.status === "ok" ? tags.state.data : [],
    forms.state.status === "ok" ? forms.state.data : [],
  );
  return (
    <section className="page">
      {crumb}
      <PageHeader title={a.name} about={`Trigger: ${trigger}.`}>
        <Badge tone={badge.tone}>{badge.label}</Badge>
      </PageHeader>
      <p className="empty">The builder for this automation's steps is on its way.</p>
    </section>
  );
}
