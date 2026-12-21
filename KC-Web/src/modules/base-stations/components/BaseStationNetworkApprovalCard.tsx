import React, { useState } from "react";

import { useSetBaseStationNetworkApproval } from "@hooks";
import { Button, Chip, Stack, Typography } from "@mui/material";
import { ConfirmDialog } from "@ui";

import { DataCard } from "@components/common/DataCard";
import { InfoGrid } from "@components/common/InfoGrid";
import { useFeedback } from "@contexts/feedback";
import { useCapabilities } from "@hooks/useCapabilities";
import { getErrorMessage } from "@utils/error-message";
import { BS_NETWORK_APPROVAL } from "@constants/messages";
import { componentSpacing } from "@theme/index";

interface BaseStationNetworkApprovalCardProps {
  bsEui: string;
  approved: boolean;
}

/**
 * Whether the base station serves every organization's endpoints; only a
 * server administrator changes it, and the station reconnects when it does.
 */
export const BaseStationNetworkApprovalCard: React.FC<
  BaseStationNetworkApprovalCardProps
> = ({ bsEui, approved }) => {
  const { isServerAdmin } = useCapabilities();
  const setApproval = useSetBaseStationNetworkApproval();
  const feedback = useFeedback();
  const [confirmOpen, setConfirmOpen] = useState(false);
  // Fixed when the dialog opens: the station's state changes under it once the change lands.
  const [next, setNext] = useState(!approved);

  const confirm = () =>
    setApproval.mutate(
      { eui: bsEui, approved: next },
      {
        onSuccess: () => {
          setConfirmOpen(false);
          feedback.success(
            next
              ? BS_NETWORK_APPROVAL.APPROVED_DONE
              : BS_NETWORK_APPROVAL.WITHDRAWN_DONE,
          );
        },
        onError: (error) =>
          feedback.error(
            getErrorMessage(error, BS_NETWORK_APPROVAL.ERR_CHANGE),
          ),
      },
    );

  return (
    <DataCard title={BS_NETWORK_APPROVAL.TITLE}>
      <Stack spacing={componentSpacing.infoGrid.rowGap}>
        <InfoGrid
          items={[
            {
              label: BS_NETWORK_APPROVAL.LABEL,
              value: (
                <Chip
                  size="small"
                  color={approved ? "success" : "default"}
                  label={
                    approved
                      ? BS_NETWORK_APPROVAL.APPROVED
                      : BS_NETWORK_APPROVAL.NOT_APPROVED
                  }
                />
              ),
            },
          ]}
        />
        <Typography variant="body2" color="text.secondary">
          {approved
            ? BS_NETWORK_APPROVAL.HINT_APPROVED
            : BS_NETWORK_APPROVAL.HINT_NOT_APPROVED}
        </Typography>
        {isServerAdmin && (
          <div>
            <Button
              variant="outlined"
              size="small"
              color={approved ? "warning" : "primary"}
              onClick={() => {
                setNext(!approved);
                setConfirmOpen(true);
              }}
            >
              {approved
                ? BS_NETWORK_APPROVAL.ACTION_WITHDRAW
                : BS_NETWORK_APPROVAL.ACTION_APPROVE}
            </Button>
          </div>
        )}
      </Stack>
      {isServerAdmin && (
        <ConfirmDialog
          open={confirmOpen}
          onClose={() => setConfirmOpen(false)}
          onConfirm={confirm}
          pending={setApproval.isPending}
          color="warning"
          title={
            next
              ? BS_NETWORK_APPROVAL.APPROVE_CONFIRM_TITLE
              : BS_NETWORK_APPROVAL.WITHDRAW_CONFIRM_TITLE
          }
          message={
            next
              ? BS_NETWORK_APPROVAL.APPROVE_CONFIRM_TEXT
              : BS_NETWORK_APPROVAL.WITHDRAW_CONFIRM_TEXT
          }
          confirmLabel={
            next
              ? BS_NETWORK_APPROVAL.ACTION_APPROVE
              : BS_NETWORK_APPROVAL.ACTION_WITHDRAW
          }
        />
      )}
    </DataCard>
  );
};
