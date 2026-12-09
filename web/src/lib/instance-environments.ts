import type { ServiceDeployment, ServiceInstance } from "../api";

export function environmentIdsForInstance(instance: ServiceInstance, deployments: ServiceDeployment[]) {
  if (instance.environmentIds) return instance.environmentIds;
  const environment = deployments.find(({ id }) => id === instance.deploymentId)?.environmentId;
  return environment ? [environment] : [];
}
