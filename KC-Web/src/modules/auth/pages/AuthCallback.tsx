import React, { useEffect, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";

import { useExchangeAuthCode } from "@hooks";
import { Alert, Box, CircularProgress, Link, Typography } from "@mui/material";

import { useOrganization } from "@contexts/OrganizationContext";
import { useSession } from "@contexts/SessionContext";
import { persistAuthSession } from "@utils/auth-session";
import { AUTH_LAYOUT, OAUTH_CALLBACK_PARAMS, ROUTES } from "@constants/app";
import {
  ACTION_RETURN_TO_LOGIN,
  ERR_AUTH_CALLBACK_EXCHANGE_FAILED,
  ERR_AUTH_CALLBACK_MISSING_CODE,
  ERR_AUTH_ORG_REQUIRED,
  MSG_AUTH_COMPLETING,
} from "@constants/messages";

const AuthCallback: React.FC = () => {
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();
  const { setOrganization } = useOrganization();
  const { setUser } = useSession();
  const [error, setError] = useState<string | null>(null);
  const { mutateAsync: exchangeAuthCode } = useExchangeAuthCode();

  useEffect(() => {
    const handleCallback = async () => {
      const code = searchParams.get(OAUTH_CALLBACK_PARAMS.CODE);
      const state = searchParams.get(OAUTH_CALLBACK_PARAMS.STATE);

      // Check for error response from provider
      const errorParam = searchParams.get(OAUTH_CALLBACK_PARAMS.ERROR);
      if (errorParam) {
        setError(ERR_AUTH_CALLBACK_EXCHANGE_FAILED);
        return;
      }

      // Validate required parameters
      if (!code || !state) {
        setError(ERR_AUTH_CALLBACK_MISSING_CODE);
        return;
      }

      try {
        const loginResponse = await exchangeAuthCode({ code, state });

        const session = persistAuthSession(loginResponse);
        setUser(session.user);
        setOrganization(session.orgId, session.orgName, session.user.id);
        navigate(ROUTES.HOME);
      } catch (err) {
        if (err instanceof Error && err.message === ERR_AUTH_ORG_REQUIRED) {
          setError(ERR_AUTH_ORG_REQUIRED);
        } else {
          setError(ERR_AUTH_CALLBACK_EXCHANGE_FAILED);
        }
      }
    };

    handleCallback();
  }, [searchParams, navigate, setOrganization, setUser, exchangeAuthCode]);

  if (error) {
    return (
      <Box
        display="flex"
        flexDirection="column"
        justifyContent="center"
        alignItems="center"
        minHeight={AUTH_LAYOUT.FULL_HEIGHT}
        gap={AUTH_LAYOUT.SPACING_MT}
      >
        <Alert severity="error">{error}</Alert>
        <Link
          component="button"
          variant="body2"
          onClick={() => navigate(ROUTES.LOGIN)}
        >
          {ACTION_RETURN_TO_LOGIN}
        </Link>
      </Box>
    );
  }

  return (
    <Box
      display="flex"
      justifyContent="center"
      alignItems="center"
      minHeight={AUTH_LAYOUT.FULL_HEIGHT}
    >
      <CircularProgress />
      <Typography sx={{ ml: AUTH_LAYOUT.SPACING_ML }}>
        {MSG_AUTH_COMPLETING}
      </Typography>
    </Box>
  );
};

export default AuthCallback;
