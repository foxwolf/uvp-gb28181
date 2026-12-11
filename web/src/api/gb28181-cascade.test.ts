import { beforeEach, describe, expect, it, vi } from "vitest";

const request = vi.hoisted(() => vi.fn());
vi.mock("@/utils/http", () => ({ http: { request } }));
vi.mock("@/api/utils", () => ({ baseUrlApi: (path: string) => `/api/${path}` }));

import {
  getCascadeBusinessGroup,
  getCascadeShares,
  listCascadePlatforms,
  replaceCascadeBusinessGroup,
  replaceCascadeShares,
  resolveCascadeQuickAccess,
  setCascadePlatformEnabled,
  setCascadePlatformPublishGroup,
  updateCascadePlatform
} from "./gb28181";

describe("cascade API contract", () => {
  beforeEach(() => request.mockReset());

  it("resolves an upstream link through the local protected endpoint without global error logging", async () => {
    const link = "http://192.168.1.2/gb28181/qr#t=abcdefghijklmnopqrstuv";
    await resolveCascadeQuickAccess(link);
    expect(request).toHaveBeenCalledWith(
      "post",
      "/api/gb28181/cascade/quick-access/resolve",
      { data: { link } },
      { showErrorMessage: false, sensitive: true }
    );
  });

  it("uses the management endpoints and keeps password write-only", async () => {
    const input: any = {
      name: "upstream",
      password: "secret",
      enabled: false,
      autoPushCatalog: true,
      recordingEnabled: true,
      rtcpKeepalive: true
    };
    await listCascadePlatforms();
    expect(request).toHaveBeenLastCalledWith("get", "/api/gb28181/cascade/platforms");
    await updateCascadePlatform(7, input, 3);
    expect(request).toHaveBeenLastCalledWith(
      "put",
      "/api/gb28181/cascade/platforms/7",
      { data: { ...input, expectedRevision: 3 } },
      { showErrorMessage: false, sensitive: true }
    );
    await setCascadePlatformEnabled(7, true, 4);
    expect(request).toHaveBeenLastCalledWith("put", "/api/gb28181/cascade/platforms/7/enabled", {
      data: { enabled: true, expectedRevision: 4 }
    });
  });

  it("round-trips projection scope without adding unsupported sessions calls", async () => {
    await getCascadeShares(7);
    expect(request).toHaveBeenLastCalledWith("get", "/api/gb28181/cascade/platforms/7/shares");
    const data = {
      scope: "channels" as const,
      devices: [],
      channels: [
        {
          sourceDeviceId: 1,
          sourceChannelId: 2,
          publishedChannelId: "34020000001320000002",
          name: "channel",
          parentOverride: "",
          ptzAllowed: false
        }
      ],
      expectedProjectionRevision: 3
    };
    await replaceCascadeShares(7, data);
    expect(request).toHaveBeenLastCalledWith("put", "/api/gb28181/cascade/platforms/7/shares", { data });
  });

  it("loads and replaces a platform business group with the projection revision", async () => {
    await getCascadeBusinessGroup(7);
    expect(request).toHaveBeenLastCalledWith("get", "/api/gb28181/cascade/platforms/7/business-group");

    const data = {
      nodes: [
        { code: "34020000002150000001", name: "运营目录", kind: "group" as const, parentCode: "34020000002000000001", sort: 0 }
      ],
      bindings: [{ sourceChannelId: 21, nodeCode: "34020000002150000001" }],
      expectedProjectionRevision: 12
    };
    await replaceCascadeBusinessGroup(7, data);
    expect(request).toHaveBeenLastCalledWith("put", "/api/gb28181/cascade/platforms/7/business-group", { data });
  });

  it("changes only the business-group publication flag with the config revision", async () => {
    await setCascadePlatformPublishGroup(7, true, 9);
    expect(request).toHaveBeenLastCalledWith("put", "/api/gb28181/cascade/platforms/7/publish-group", {
      data: { publishGroup: true, expectedRevision: 9 }
    });
  });

  it("submits sharing mode, resources, permissions and directory changes in one revision request", async () => {
    const data = {
      nodes: [],
      bindings: [],
      resourceChanges: {
        shareChannelIds: [21],
        unshareChannelIds: [22],
        channelPermissions: [{ sourceChannelId: 21, ptzAllowed: true }]
      },
      expectedProjectionRevision: 12,
      expectedConfigRevision: 9,
      publishGroup: true
    };
    await replaceCascadeBusinessGroup(7, data);
    expect(request).toHaveBeenCalledTimes(1);
    expect(request).toHaveBeenCalledWith("put", "/api/gb28181/cascade/platforms/7/business-group", { data });
  });
});
