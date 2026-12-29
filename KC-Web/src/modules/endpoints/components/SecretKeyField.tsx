/**
 * A session key field of the End Point form. A key the service has stored is
 * never sent with the endpoint and is never shown: the field stays empty and
 * masked. A typed or generated key replaces it, and can be copied while it is
 * in the field; a key that may be removed offers a confirmed Remove that
 * takes effect on save.
 */

import React, { useState } from "react";

import { Button, IconButton, InputAdornment, Tooltip } from "@mui/material";
import { ConfirmDialog } from "@ui";

import { useClipboard } from "@hooks/useClipboard";
import { NEW_SECRET_AUTOCOMPLETE } from "@constants/app";
import { ENDPOINT_FORM } from "@constants/messages";
import {
  CheckCircleIcon,
  ContentCopyIcon,
  VisibilityIcon,
  VisibilityOffIcon,
} from "@theme/icons";
import { componentSpacing } from "@theme/index";

import type { EndpointFormState } from "../hooks";
import type { EndpointField } from "../utils/endpoint-validation";
import { EndpointTextField } from "./EndpointTextField";

interface SecretKeyFieldProps {
  form: EndpointFormState;
  field: EndpointField;
  label: string;
  helper: string;
  onGenerate: () => void;
  /** The endpoint has a stored key, which the field can only replace. */
  stored?: boolean;
  /** Marks the stored key for removal on save; absent when it cannot be removed. */
  onRemove?: () => void;
  /** The stored key is marked for removal. */
  removed?: boolean;
}

export const SecretKeyField: React.FC<SecretKeyFieldProps> = ({
  form,
  field,
  label,
  helper,
  onGenerate,
  stored = false,
  onRemove,
  removed = false,
}) => {
  const [shown, setShown] = useState(false);
  const [confirmingRemoval, setConfirmingRemoval] = useState(false);
  const clipboard = useClipboard();

  const typed = String(form.values[field]);
  const storedAndHidden = !typed && stored;
  const copied = clipboard.copiedField === field;

  const confirmRemoval = () => {
    setShown(false);
    setConfirmingRemoval(false);
    onRemove?.();
  };

  const placeholder =
    removed && !typed
      ? ENDPOINT_FORM.PLACEHOLDER_KEY_REMOVED
      : storedAndHidden
        ? ENDPOINT_FORM.PLACEHOLDER_KEY_STORED
        : undefined;
  const toggleLabel = shown
    ? ENDPOINT_FORM.ACTION_HIDE_KEY
    : ENDPOINT_FORM.ACTION_SHOW_KEY;
  const copyLabel = copied
    ? ENDPOINT_FORM.LABEL_KEY_COPIED
    : ENDPOINT_FORM.ACTION_COPY_KEY;

  return (
    <>
      <EndpointTextField
        form={form}
        field={field}
        label={label}
        helper={helper}
        size={componentSpacing.gridSpan.full}
        placeholder={placeholder}
        type={shown ? "text" : "password"}
        inputProps={{
          autoComplete: NEW_SECRET_AUTOCOMPLETE,
          spellCheck: false,
        }}
        InputProps={{
          endAdornment: (
            <InputAdornment position="end">
              <Tooltip title={toggleLabel}>
                <span>
                  <IconButton
                    size="small"
                    aria-label={toggleLabel}
                    onClick={() => setShown((current) => !current)}
                  >
                    {shown ? (
                      <VisibilityOffIcon fontSize="small" />
                    ) : (
                      <VisibilityIcon fontSize="small" />
                    )}
                  </IconButton>
                </span>
              </Tooltip>
              <Tooltip title={copyLabel}>
                <span>
                  <IconButton
                    size="small"
                    aria-label={copyLabel}
                    disabled={!typed}
                    onClick={() => clipboard.copy(typed, field)}
                  >
                    {copied ? (
                      <CheckCircleIcon fontSize="small" color="success" />
                    ) : (
                      <ContentCopyIcon fontSize="small" />
                    )}
                  </IconButton>
                </span>
              </Tooltip>
              <Button size="small" onClick={onGenerate}>
                {ENDPOINT_FORM.BUTTON_GENERATE}
              </Button>
              {onRemove && (
                <Button
                  size="small"
                  color="error"
                  onClick={() => setConfirmingRemoval(true)}
                >
                  {ENDPOINT_FORM.ACTION_REMOVE_KEY}
                </Button>
              )}
            </InputAdornment>
          ),
        }}
      />
      {onRemove && (
        <ConfirmDialog
          open={confirmingRemoval}
          title={ENDPOINT_FORM.DIALOG_REMOVE_KEY_TITLE}
          message={ENDPOINT_FORM.DIALOG_REMOVE_KEY_MESSAGE}
          confirmLabel={ENDPOINT_FORM.BUTTON_REMOVE_KEY}
          onConfirm={confirmRemoval}
          onClose={() => setConfirmingRemoval(false)}
        />
      )}
    </>
  );
};
